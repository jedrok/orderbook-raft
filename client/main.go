package main

import (
	"context"
	"log"
	"time"

	pb "orderbook-raft/api"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
)

func main() {

	conn, err := grpc.NewClient("127.0.0.1:50000", grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		log.Fatalf("dial: %v", err)
	}
	defer conn.Close()

	client := pb.NewOrderBookClient(conn)

	// start stream in the background
	go func() {
		log.Println("connecting to live feed...")
		stream, err := client.StreamTrades(context.Background(), &pb.StreamTradesRequest{})
		if err != nil {
			log.Fatalf("failed to connect: %v", err)
		}

		for {
			trade, err := stream.Recv()
			if err != nil {
				// Surface gRPC code so ResourceExhausted vs disconnect is obvious
				if st, ok := status.FromError(err); ok {
					log.Printf("stream ended: code=%s msg=%s", st.Code(), st.Message())
				} else {
					log.Printf("stream disconnected or ended: %v", err)
				}
				return
			}
			log.Printf("Trade matched! ID: %s | Price: %d | Qty: %d", trade.TradeId, trade.PriceTicks, trade.Quantity)
		}
	}()

	time.Sleep(100 * time.Millisecond)

	log.Println("submitting orders")

	// resting sell order
	sellRes, err := client.Submit(context.Background(), &pb.SubmitRequest{
		ClientOrderId: "sell-1",
		Side:          pb.Side_SELL,
		PriceTicks:    100,
		Quantity:      5,
	})
	if err != nil {
		log.Fatalf("Submit failed: %v", err)
	}
	log.Printf("Submitted Sell Order: Accepted=%v, OrderID=%s, RejectReason='%s'", sellRes.Accepted, sellRes.OrderId, sellRes.RejectReason)

	// aggressive buy order that crosses the spread
	buyRes, err := client.Submit(context.Background(), &pb.SubmitRequest{
		ClientOrderId: "buy-1",
		Side:          pb.Side_BUY,
		PriceTicks:    105,
		Quantity:      3,
	})
	if err != nil {
		log.Fatalf("Submit failed: %v", err)
	}
	log.Printf("Submitted Buy Order: Accepted=%v, OrderID=%s, RejectReason='%s'", buyRes.Accepted, buyRes.OrderId, buyRes.RejectReason)

	// invalid order, server now returns InvalidArgument instead of Accepted=false
	_, err = client.Submit(context.Background(), &pb.SubmitRequest{
		ClientOrderId: "bad-1",
		Side:          pb.Side_BUY,
		PriceTicks:    0, // should be rejected
		Quantity:      10,
	})
	if err != nil {
		if st, ok := status.FromError(err); ok {
			log.Printf("Submitted Bad Order: gRPC code=%s msg=%s", st.Code(), st.Message())
		} else {
			log.Printf("Submitted Bad Order: error=%v", err)
		}
	} else {
		log.Printf("Submitted Bad Order: unexpectedly accepted")
	}

	time.Sleep(1 * time.Second)
	log.Println("Client shutting down cleanly")
}
