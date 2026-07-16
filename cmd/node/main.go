package main

import (
	"context"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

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

func (p *walProposer) Propose(ctx context.Context, cmd orderbook.Command) (orderbook.ApplyResult, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	// Stamp wall clock once here so Apply never calls time.Now()
	// On WAL replay the timestamp is already on the command and this is skipped
	if cmd.TimestampUnixNs == 0 {
		cmd.TimestampUnixNs = time.Now().UnixNano()
	}

	// Reject bad commands before they hit the WAL
	if err := orderbook.Validate(cmd); err != nil {
		return orderbook.ApplyResult{}, err
	}

	// append to WAL first
	if err := p.wal.Append(cmd); err != nil {
		// fsync/write failure should surface as error so client is not acknowledged
		return orderbook.ApplyResult{}, fmt.Errorf("Wal append failed: %w", err)
	}

	// apply to in memory state
	newState, result, err := orderbook.Apply(p.state, cmd)
	if err != nil {
		return orderbook.ApplyResult{}, fmt.Errorf("Orderbook apply failed: %w", err)
	}
	p.state = newState

	return result, nil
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
	err = wal.Replay(func(cmd orderbook.Command) error {
		// Fail hard on apply errors so we never serve a lying book
		var applyErr error
		state, _, applyErr = orderbook.Apply(state, cmd)
		return applyErr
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

	// Serve in the background so main can wait on SIGTERM/SIGINT
	errCh := make(chan error, 1)
	go func() {
		log.Println("Orderbook server listening on :50000...")
		errCh <- grpcServer.Serve(listener)
	}()

	// Graceful shutdown: finish in-flight RPCs, then close WAL
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	select {
	case sig := <-sigCh:
		log.Printf("Received %v, shutting down gracefully...", sig)
		grpcServer.GracefulStop()
	case err := <-errCh:
		if err != nil {
			log.Fatalf("gRPC server failed: %v", err)
		}
	}
}
