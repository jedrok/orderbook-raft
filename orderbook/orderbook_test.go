package orderbook

import (
	"reflect"
	"testing"
)

// resting sell order should fill fully or partially an incoming buy at or above its price
// must ensure trade is produced,price used is the resting order's price  and remaining quantities are correct on both sides
func TestApply_SimpleCross(t *testing.T) {
	s := NewState()

	// maker submits sell 10 @ $100
	Apply(s, Command{Type: CommandSubmit, ClientOrderID: "hahswercd", Side: Sell, PriceTicks: 100, Quantity: 10, TimestampUnixNs: 1})

	// taker submits buy 5 @ $105
	_, result, err := Apply(s, Command{Type: CommandSubmit, ClientOrderID: "ajdnfieiy", Side: Buy, PriceTicks: 105, Quantity: 5, TimestampUnixNs: 2})

	if err != nil {
		t.Fatalf("Unexpected error: %v", err)
	}
	trades := result.Trades
	if len(trades) != 1 {
		t.Fatalf("Expected 1 trade, got %d", len(trades))
	}
	if trades[0].PriceTicks != 100 {
		t.Errorf("Expected trade price to be maker's 100, got %d", trades[0].PriceTicks)
	}
	if trades[0].Quantity != 5 {
		t.Errorf("Expected trade quantity 5, got %d", trades[0].Quantity)
	}
	// C1: trade id comes from TradeSeq, timestamp from command.
	if trades[0].ID != "t-1" {
		t.Errorf("Expected trade id t-1, got %s", trades[0].ID)
	}
	if trades[0].TimestampUnixNs != 2 {
		t.Errorf("Expected timestamp 2, got %d", trades[0].TimestampUnixNs)
	}
	if s.Asks[100][0].Quantity != 5 {
		t.Errorf("Expected resting order to have 5 quantity left, got %d", s.Asks[100][0].Quantity)
	}
}

// incoming order that does not cross the best opposite price should rest on the book untouched producing no trade
func TestApply_NoCross_RestsOnBook(t *testing.T) {
	s := NewState()

	// submit sell 10 @ $100
	Apply(s, Command{Type: CommandSubmit, ClientOrderID: "naxhcudi", Side: Sell, PriceTicks: 100, Quantity: 10})

	// submit buy 10 @ $90 too low and wont cross
	_, result, _ := Apply(s, Command{Type: CommandSubmit, ClientOrderID: "aowieurs", Side: Buy, PriceTicks: 90, Quantity: 10})

	if len(result.Trades) != 0 {
		t.Fatalf("Expected 0 trades, got %d", len(result.Trades))
	}
	if len(s.Bids[90]) != 1 {
		t.Errorf("Expected incoming buy order to rest on book at 90")
	}
	if len(s.Asks[100]) != 1 {
		t.Errorf("Expected resting sell order to remain on book at 100")
	}
}

// large incoming order should walk through multiple price levels and multiple resting orders
// producing multiple trades until either its fully filled or the book runs out of crossable liquidity
func TestApply_WalksMultipleLevels(t *testing.T) {
	s := NewState()

	// resting sells at 100 and 105
	Apply(s, Command{Type: CommandSubmit, ClientOrderID: "vxfsyw", Side: Sell, PriceTicks: 100, Quantity: 10})
	Apply(s, Command{Type: CommandSubmit, ClientOrderID: "mxnchdue", Side: Sell, PriceTicks: 105, Quantity: 10})

	// large buy at 110 for 15 qty
	_, result, _ := Apply(s, Command{Type: CommandSubmit, ClientOrderID: "xcdfsts", Side: Buy, PriceTicks: 110, Quantity: 15})

	trades := result.Trades
	if len(trades) != 2 {
		t.Fatalf("Expected 2 trades, got %d", len(trades))
	}
	if trades[0].PriceTicks != 100 || trades[0].Quantity != 10 {
		t.Errorf("First trade should clear the 100 level. Got price %d, qty %d", trades[0].PriceTicks, trades[0].Quantity)
	}
	if trades[1].PriceTicks != 105 || trades[1].Quantity != 5 {
		t.Errorf("Second trade should partially clear 105 level. Got price %d, qty %d", trades[1].PriceTicks, trades[1].Quantity)
	}

	// remove 100 level and 105 should have 5 left
	if len(s.Asks[100]) != 0 {
		t.Errorf("Expected 100 level to be completely gone")
	}
	if s.Asks[105][0].Quantity != 5 {
		t.Errorf("Expected 5 quantity left at 105")
	}
}

// two orders resting at the same price must fill in the order they arrived FIFO
// earlier one fills first not partially both
func TestApply_PriceTimePriority_FIFO(t *testing.T) {
	s := NewState()

	// identical sells at 100. mysell came first
	Apply(s, Command{Type: CommandSubmit, ClientOrderID: "mysell", Side: Sell, PriceTicks: 100, Quantity: 10})
	Apply(s, Command{Type: CommandSubmit, ClientOrderID: "brosell", Side: Sell, PriceTicks: 100, Quantity: 10})

	// buy 15 at 100
	_, result, _ := Apply(s, Command{Type: CommandSubmit, ClientOrderID: "dudebuy", Side: Buy, PriceTicks: 100, Quantity: 15})

	trades := result.Trades
	if len(trades) != 2 {
		t.Fatalf("Expected 2 trades, got %d", len(trades))
	}
	if trades[0].Quantity != 10 {
		t.Errorf("Expected mysell to be fully filled first (qty 10), got %d", trades[0].Quantity)
	}
	if trades[1].Quantity != 5 {
		t.Errorf("Expected bro to be partially filled (qty 5), got %d", trades[1].Quantity)
	}
	if s.Asks[100][0].ClientOrderID != "brosell" || s.Asks[100][0].Quantity != 5 {
		t.Errorf("Expected brosell's order to be only one left with 5 qty")
	}
}

// submitting the same ClientOrderID twice has no effect and is marked Duplicate (C2)
func TestApply_DuplicateClientOrderID_IsIdempotent(t *testing.T) {
	s := NewState()

	cmd := Command{Type: CommandSubmit, ClientOrderID: "doubledealer", Side: Buy, PriceTicks: 100, Quantity: 10}

	_, first, err := Apply(s, cmd)
	if err != nil {
		t.Fatalf("first submit: %v", err)
	}
	_, second, err := Apply(s, cmd)
	if err != nil {
		t.Fatalf("second submit: %v", err)
	}

	if !second.Duplicate {
		t.Errorf("Expected Duplicate=true on second submit")
	}
	if second.OrderID != first.OrderID {
		t.Errorf("Expected duplicate to return original order id %s, got %s", first.OrderID, second.OrderID)
	}
	if len(s.Bids[100]) != 1 {
		t.Errorf("Expected exactly 1 order on the book, got %d", len(s.Bids[100]))
	}
	if s.NewOrderID != 2 {
		t.Errorf("Expected NewOrderID to only increment once, got %d", s.NewOrderID)
	}
	order := s.Bids[100][0]

	if order.Quantity != 10 {
		t.Errorf("Expected qty 10 got %d", order.Quantity)
	}
}

// empty ClientOrderID is rejected (C2)
func TestApply_EmptyClientOrderID_Rejected(t *testing.T) {
	s := NewState()
	_, _, err := Apply(s, Command{Type: CommandSubmit, ClientOrderID: "", Side: Buy, PriceTicks: 100, Quantity: 1})
	if err != ErrEmptyClientOrderID {
		t.Fatalf("expected ErrEmptyClientOrderID, got %v", err)
	}
}

// cancelling resting order removes it from the book
// if an order comes in later that would have crossed it, it should not match againts it anymore
func TestApply_Cancel_RemovesRestingOrder(t *testing.T) {
	s := NewState()

	Apply(s, Command{Type: CommandSubmit, ClientOrderID: "seller", Side: Sell, PriceTicks: 100, Quantity: 10})

	_, cancelResult, err := Apply(s, Command{Type: CommandCancel, OrderID: "1"})
	if err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if !cancelResult.Canceled {
		t.Errorf("Expected Canceled=true for known order")
	}

	// buyer tries to cross
	_, result, _ := Apply(s, Command{Type: CommandSubmit, ClientOrderID: "buyer", Side: Buy, PriceTicks: 105, Quantity: 10})

	if len(result.Trades) != 0 {
		t.Errorf("Expected 0 trades because the resting order was cancelled, got %d", len(result.Trades))
	}
	if len(s.Asks[100]) != 0 {
		t.Errorf("Expected 100 level Ask to be empty after cancel")
	}
}

// cancelling order_id that does not exist must return Canceled=false, no error (M1)
func TestApply_Cancel_UnknownOrderID_NoError(t *testing.T) {
	s := NewState()

	// cancel id
	_, result, err := Apply(s, Command{Type: CommandCancel, OrderID: "7373636"})

	if err != nil {
		t.Errorf("Expected no error when cancelling unknown ID, got %v", err)
	}
	if result.Canceled {
		t.Errorf("Expected Canceled=false for unknown order id")
	}
}

// applying identical sequence of commands to two separate states must give identical book state result
// including trade ids/timestamps now that Apply is deterministic (C1)
func TestApply_DeterministicAcrossIndependentRuns(t *testing.T) {
	state1 := NewState()
	state2 := NewState()

	commands := []Command{
		{Type: CommandSubmit, ClientOrderID: "1", Side: Buy, PriceTicks: 100, Quantity: 10, TimestampUnixNs: 100},
		{Type: CommandSubmit, ClientOrderID: "2", Side: Sell, PriceTicks: 110, Quantity: 5, TimestampUnixNs: 200},
		{Type: CommandSubmit, ClientOrderID: "3", Side: Buy, PriceTicks: 115, Quantity: 15, TimestampUnixNs: 300},
		{Type: CommandCancel, OrderID: "1"},
		{Type: CommandSubmit, ClientOrderID: "4", Side: Sell, PriceTicks: 100, Quantity: 50, TimestampUnixNs: 400},
	}

	for _, cmd := range commands {
		_, r1, err1 := Apply(state1, cmd)
		_, r2, err2 := Apply(state2, cmd)

		if err1 != nil || err2 != nil {
			t.Fatal("unexpected error")
		}

		// Full trade equality — ids and timestamps must match too (C1).
		if !reflect.DeepEqual(r1.Trades, r2.Trades) {
			t.Fatalf("trade streams diverged: %+v vs %+v", r1.Trades, r2.Trades)
		}
		if r1.OrderID != r2.OrderID || r1.Canceled != r2.Canceled || r1.Duplicate != r2.Duplicate {
			t.Fatalf("apply results diverged: %+v vs %+v", r1, r2)
		}
	}

	if !reflect.DeepEqual(state1, state2) {
		t.Fatal("states diverged")
	}
}

// sell aggressor path should match resting bids (minor gap called out in mentorship notes)
func TestApply_SellAggressor_CrossesBid(t *testing.T) {
	s := NewState()
	Apply(s, Command{Type: CommandSubmit, ClientOrderID: "bid1", Side: Buy, PriceTicks: 100, Quantity: 5, TimestampUnixNs: 1})
	_, result, err := Apply(s, Command{Type: CommandSubmit, ClientOrderID: "ask1", Side: Sell, PriceTicks: 95, Quantity: 3, TimestampUnixNs: 2})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(result.Trades) != 1 {
		t.Fatalf("expected 1 trade, got %d", len(result.Trades))
	}
	if result.Trades[0].PriceTicks != 100 {
		t.Errorf("expected resting bid price 100, got %d", result.Trades[0].PriceTicks)
	}
	if s.Bids[100][0].Quantity != 2 {
		t.Errorf("expected 2 qty left on bid, got %d", s.Bids[100][0].Quantity)
	}
}
