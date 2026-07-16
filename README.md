# Orderbook-Raft

A limit order book with price-time priority matching that I'm building to learn/demo distributed systems stuff. Right now it's a single node with crash recovery via a write-ahead log. Next step is replicating it across a Raft cluster so it survives a node dying.

## Where it's at

- Phase 1 is done: single node, matching engine, WAL so it survives a
  crash, gRPC API, live trade feed. Tested by actually killing the
  process and restarting it, works.
- Phase 2 (not started): 3-node Raft cluster, kill the leader and watch
  it recover.

## Before you run this

You'll need:

- Go 1.22+
- `protoc`
  - Fedora: `sudo dnf install protobuf-compiler`
  - Ubuntu/Debian: `sudo apt install protobuf-compiler`
- the Go protoc plugins:
  
  ```bash
  go install google.golang.org/protobuf/cmd/protoc-gen-go@latest
  go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@latest
  ```
  
  and make sure `~/go/bin` is on your PATH or protoc won't find them.

## Setup

```bash
git clone <this-repo-url>
cd orderbook-raft

make tidy    # pulls down go deps
make proto   # generates go code from the .proto file
make build   # just to make sure everything compiles
make test    # run all tests 
```

## Running it

Terminal 1, start the server:

```bash
make run-node
```

It'll create an `orderbook.wal` file, replay whatever's in it (empty
the first time) and start listening on `:50000`.

Terminal 2, run the demo client:

```bash
make run-client
```

It connects, subscribes to the trade feed, fires off a sell order and
a buy order that crosses it so you'll see a live trade print out in terminal and
one bad order to show the validation rejecting it.

## How to test crash recovery

1. Run the node, run the client once, note the order IDs it prints.
2. Ctrl+C the node (or `kill -9` it if you want to be mean about it).
3. Start it back up with `make run-node` - you'll see it log that it's
   replaying the WAL.
4. Change the `ClientOrderId` values in `client/main.go` to something
   new (otherwise it just thinks you're retrying the same orders) and
   run the client again.
5. The order IDs keep counting up from before instead of starting back
   at 1 - that means the WAL replay actually rebuilt the book properly and its not just an empty one.

## 
