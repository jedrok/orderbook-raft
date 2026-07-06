package server

import (
	"context"
	"fmt"
	"sync"

	pb "orderbook-raft/api"
	"orderbook-raft/orderbook"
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
		return 0, fmt.Errorf("Invalid side: %v", s)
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

type Proposer interface {
	Propose(ctx context.Context, cmd orderbook.Command) (orderID string, trades []orderbook.Trade, err error)
}

type Server struct {
	pb.UnimplementedOrderBookServer
	proposer    Proposer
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
	if req.Quantity <= 0 {
		return &pb.SubmitResponse{
			Accepted:     false,
			RejectReason: "quantity must be greater than zero",
		}, nil
	}

	if req.PriceTicks <= 0 {
		return &pb.SubmitResponse{
			Accepted:     false,
			RejectReason: "price must be greater than zero",
		}, nil
	}

	// convert the side
	side, err := pbSideToOrderbookSide(req.Side)
	if err != nil {
		return &pb.SubmitResponse{
			Accepted:     false,
			RejectReason: err.Error(),
		}, nil
	}

	cmd := orderbook.Command{
		Type:          orderbook.CommandSubmit,
		ClientOrderID: req.ClientOrderId,
		Side:          side,
		PriceTicks:    req.PriceTicks,
		Quantity:      req.Quantity,
	}

	// send command to WAL thru the proposer interface
	orderID, trades, err := s.proposer.Propose(ctx, cmd)
	if err != nil {
		return &pb.SubmitResponse{
			Accepted:     false,
			RejectReason: fmt.Sprintf("Failed to propose order: %v", err),
		}, nil
	}

	// blast any generated trades to subs
	if len(trades) > 0 {
		s.publishTrades(trades)
	}

	return &pb.SubmitResponse{
		OrderId:  orderID,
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
				// client is slow remove them
				delete(s.subscribers, ch)
				close(ch)
			}
		}
	}
}

func (s *Server) Cancel(ctx context.Context, req *pb.CancelRequest) (*pb.CancelResponse, error) {
	if req.OrderId == "" {
		return &pb.CancelResponse{
			Cancelled: false,
			Reason:    "order_id cant be empty",
		}, nil
	}

	cmd := orderbook.Command{
		Type:    orderbook.CommandCancel,
		OrderID: req.OrderId,
	}

	_, _, err := s.proposer.Propose(ctx, cmd)
	if err != nil {
		return &pb.CancelResponse{
			Cancelled: false,
			Reason:    fmt.Sprintf("Failed to execute cancel: %v", err),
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
				// client was  closed by publishtrades
				return nil
			}
			if err := stream.Send(trade); err != nil {
				return err
			}
		}
	}
}
