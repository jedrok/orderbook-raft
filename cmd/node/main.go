package main

import (
	"context"
	"fmt"
	"log"
	"net"
	"sync"

	pb "orderbook-raft/api"
	"orderbook-raft/orderbook"
	"orderbook-raft/server"
	"orderbook-raft/storage"

	"google.golang.org/grpc"
)

type walProposer struct {
	mu    sync.Mutex
	wal   *storage.WAL
	state *orderbook.State
}

func NewWALProposer(wal *storage.WAL, warmState *orderbook.State) server.Proposer {
	return &walProposer{
		wal:   wal,
		state: warmState,
	}
}

func (p *walProposer) Propose(ctx context.Context, cmd orderbook.Command) (string, []orderbook.Trade, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	// append to WAL first
	if err := p.wal.Append(cmd); err != nil {
		return "", nil, fmt.Errorf("Wal append failed: %w", err)
	}

	// apply to in memory state
	newState, trades, err := orderbook.Apply(p.state, cmd)
	if err != nil {
		return "", nil, fmt.Errorf("Orderbook apply failed: %w", err)
	}
	p.state = newState

	// resolve order id
	var orderID string
	switch cmd.Type {
	case orderbook.CommandSubmit:
		orderID = p.state.SeenClientOrderIDs[cmd.ClientOrderID]
	case orderbook.CommandCancel:
		orderID = cmd.OrderID
	}

	return orderID, trades, nil
}

func main() {
	walPath := "orderbook.wal"

	// open file
	wal, err := storage.Open(walPath)
	if err != nil {
		log.Fatalf("Failed to open WAL: %v", err)
	}
	defer wal.Close()

	// instantiate new state
	state := orderbook.NewState()

	// replay history to get memory warmed up
	log.Println("Replaying WAL logs into memory..")
	err = wal.Replay(func(cmd orderbook.Command) {
		state, _, _ = orderbook.Apply(state, cmd)
	})
	if err != nil {
		log.Fatalf("Failed to replay WAL: %v", err)
	}
	log.Println("WAL replay finished. State is now warm")

	// wrap state in adapter
	proposer := NewWALProposer(wal, state)

	// setup grpc
	grpcServer := grpc.NewServer()
	pb.RegisterOrderBookServer(grpcServer, server.New(proposer))

	listener, err := net.Listen("tcp", ":50000")
	if err != nil {
		log.Fatalf("Failed to listen: %v", err)
	}

	log.Println("Orderbook server listening on :50000...")
	if err := grpcServer.Serve(listener); err != nil {
		log.Fatalf("gRPC server failed: %v", err)
	}
}
