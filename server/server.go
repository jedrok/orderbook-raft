package server

import (
	"context"
	"errors"
	"sync"

	pb "orderbook-raft/api"
	"orderbook-raft/orderbook"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// pbSideToOrderbookSide converts the wire-format Side generated from
// api/orderbook.proto into the orderbook own internal Side type
func pbSideToOrderbookSide(s pb.Side) (orderbook.Side, error) {
	switch s {
	case pb.Side_BUY:
		return orderbook.Buy, nil
	case pb.Side_SELL:
		return orderbook.Sell, nil
	default:
		return 0, orderbook.ErrInvalidSide
	}
}

// orderbookSideToPBSide does opposite of bpSideToOrderbookSide
func orderbookSideToPBSide(s orderbook.Side) pb.Side {
	switch s {
	case orderbook.Buy:
		return pb.Side_BUY
	case orderbook.Sell:
		return pb.Side_SELL
	default:
		return pb.Side_SIDE_UNSPECIFIED
	}
}

// Proposer is the durability + apply seam (WAL today, Raft later)
// Returns ApplyResult so the API layer does not invent order IDs
type Proposer interface {
	Propose(ctx context.Context, cmd orderbook.Command) (orderbook.ApplyResult, error)
}

type Server struct {
	pb.UnimplementedOrderBookServer
	proposer Proposer
	// submitMu serializes Propose+publish so trade tape order matches apply order
	submitMu    sync.Mutex
	mu          sync.Mutex
	subscribers map[chan *pb.Trade]struct{}
}

func New(p Proposer) *Server {
	return &Server{
		proposer:    p,
		subscribers: make(map[chan *pb.Trade]struct{}),
	}
}

func (s *Server) Submit(ctx context.Context, req *pb.SubmitRequest) (*pb.SubmitResponse, error) {
	// Edge validation maps cleanly to gRPC codes, Apply validates again
	if req.ClientOrderId == "" {
		return nil, status.Error(codes.InvalidArgument, orderbook.ErrEmptyClientOrderID.Error())
	}
	if req.Quantity <= 0 {
		return nil, status.Error(codes.InvalidArgument, orderbook.ErrInvalidQuantity.Error())
	}
	if req.PriceTicks <= 0 {
		return nil, status.Error(codes.InvalidArgument, orderbook.ErrInvalidPrice.Error())
	}

	side, err := pbSideToOrderbookSide(req.Side)
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}

	cmd := orderbook.Command{
		Type:          orderbook.CommandSubmit,
		ClientOrderID: req.ClientOrderId,
		Side:          side,
		PriceTicks:    req.PriceTicks,
		Quantity:      req.Quantity,
	}

	// Hold submitMu across propose + publish so concurrent submits cannot
	// reorder the trade stream relative to apply order
	s.submitMu.Lock()
	result, err := s.proposer.Propose(ctx, cmd)
	if err != nil {
		s.submitMu.Unlock()
		// Infra or unexpected failures are real status codes, not Accepted:false
		return nil, mapProposeErr(err)
	}

	if len(result.Trades) > 0 {
		s.publishTrades(result.Trades)
	}
	s.submitMu.Unlock()

	// Explicit duplicate response: same order id and not a silent "accepted"
	if result.Duplicate {
		return &pb.SubmitResponse{
			OrderId:      result.OrderID,
			Accepted:     false,
			RejectReason: "duplicate client_order_id",
		}, nil
	}

	return &pb.SubmitResponse{
		OrderId:  result.OrderID,
		Accepted: true,
	}, nil
}

func (s *Server) publishTrades(trades []orderbook.Trade) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for _, t := range trades {

		// convert to protobuf format
		pbTrade := &pb.Trade{
			TradeId:            t.ID,
			RestingOrderId:     t.RestingOrderID,
			AggressorOrderId:   t.AggressorOrderID,
			PriceTicks:         t.PriceTicks,
			Quantity:           t.Quantity,
			TimestampUnixNanos: t.TimestampUnixNs,
		}

		for ch := range s.subscribers {
			select {
			case ch <- pbTrade:
				// Successfully queued for this client
			default:
				// Slow client: drop them; stream handler surfaces ResourceExhausted (M3).
				delete(s.subscribers, ch)
				close(ch)
			}
		}
	}
}

func (s *Server) Cancel(ctx context.Context, req *pb.CancelRequest) (*pb.CancelResponse, error) {
	if req.OrderId == "" {
		return nil, status.Error(codes.InvalidArgument, orderbook.ErrEmptyOrderID.Error())
	}

	cmd := orderbook.Command{
		Type:    orderbook.CommandCancel,
		OrderID: req.OrderId,
	}

	s.submitMu.Lock()
	result, err := s.proposer.Propose(ctx, cmd)
	s.submitMu.Unlock()
	if err != nil {
		return nil, mapProposeErr(err)
	}

	// Unknown ids are not cancelled
	if !result.Canceled {
		return &pb.CancelResponse{
			Cancelled: false,
			Reason:    "order not found",
		}, nil
	}

	return &pb.CancelResponse{
		Cancelled: true,
	}, nil
}

func (s *Server) StreamTrades(req *pb.StreamTradesRequest, stream pb.OrderBook_StreamTradesServer) error {
	ch := make(chan *pb.Trade, 100)

	s.mu.Lock()
	s.subscribers[ch] = struct{}{}
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		if _, exists := s.subscribers[ch]; exists {
			delete(s.subscribers, ch)
			close(ch)
		}
		s.mu.Unlock()
	}()

	for {
		select {
		case <-stream.Context().Done():
			// client disconnected
			return stream.Context().Err()
		case trade, ok := <-ch:
			if !ok {
				// Channel closed by publishTrades on slow consumer, not a clean end
				return status.Error(codes.ResourceExhausted, "trade stream consumer too slow")
			}
			if err := stream.Send(trade); err != nil {
				return err
			}
		}
	}
}

// mapProposeErr turns proposer/WAL failures into proper gRPC codes
func mapProposeErr(err error) error {
	if err == nil {
		return nil
	}
	// Validation errors that slipped through still map to InvalidArgument
	switch {
	case errors.Is(err, orderbook.ErrEmptyClientOrderID),
		errors.Is(err, orderbook.ErrEmptyOrderID),
		errors.Is(err, orderbook.ErrInvalidQuantity),
		errors.Is(err, orderbook.ErrInvalidPrice),
		errors.Is(err, orderbook.ErrInvalidSide):
		return status.Error(codes.InvalidArgument, err.Error())
	default:
		return status.Errorf(codes.Internal, "propose failed: %v", err)
	}
}
