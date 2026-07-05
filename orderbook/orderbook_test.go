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
	Apply(s, Command{Type: CommandSubmit, ClientOrderID: "hahswercd", Side: Sell, PriceTicks: 100, Quantity: 10})

	// taker submits buy 5 @ $105
	_, trades, err := Apply(s, Command{Type: CommandSubmit, ClientOrderID: "ajdnfieiy", Side: Buy, PriceTicks: 105, Quantity: 5})

	if err != nil {
		t.Fatalf("Unexpected error: %v", err)
	}
	if len(trades) != 1 {
		t.Fatalf("Expected 1 trade, got %d", len(trades))
	}
	if trades[0].PriceTicks != 100 {
		t.Errorf("Expected trade price to be maker's 100, got %d", trades[0].PriceTicks)
	}
	if trades[0].Quantity != 5 {
		t.Errorf("Expected trade quantity 5, got %d", trades[0].Quantity)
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
	_, trades, _ := Apply(s, Command{Type: CommandSubmit, ClientOrderID: "aowieurs", Side: Buy, PriceTicks: 90, Quantity: 10})

	if len(trades) != 0 {
		t.Fatalf("Expected 0 trades, got %d", len(trades))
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
	_, trades, _ := Apply(s, Command{Type: CommandSubmit, ClientOrderID: "xcdfsts", Side: Buy, PriceTicks: 110, Quantity: 15})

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
	_, trades, _ := Apply(s, Command{Type: CommandSubmit, ClientOrderID: "dudebuy", Side: Buy, PriceTicks: 100, Quantity: 15})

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

// submitting the same ClientOrderID twice has no effect
func TestApply_DuplicateClientOrderID_IsIdempotent(t *testing.T) {
	s := NewState()

	cmd := Command{Type: CommandSubmit, ClientOrderID: "doubledealer", Side: Buy, PriceTicks: 100, Quantity: 10}

	Apply(s, cmd) // first order
	Apply(s, cmd) // second oder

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

// cancelling resting order removes it from the book
// if an order comes in later that would have crossed it, it should not match againts it anymore
func TestApply_Cancel_RemovesRestingOrder(t *testing.T) {
	s := NewState()

	Apply(s, Command{Type: CommandSubmit, ClientOrderID: "seller", Side: Sell, PriceTicks: 100, Quantity: 10})

	Apply(s, Command{Type: CommandCancel, OrderID: "1"})

	// buyer tries to cross
	_, trades, _ := Apply(s, Command{Type: CommandSubmit, ClientOrderID: "buyer", Side: Buy, PriceTicks: 105, Quantity: 10})

	if len(trades) != 0 {
		t.Errorf("Expected 0 trades because the resting order was cancelled, got %d", len(trades))
	}
	if len(s.Asks[100]) != 0 {
		t.Errorf("Expected 100 level Ask to be empty after cancel")
	}
}

// cancelling order_id that does not exist must return gracefully
func TestApply_Cancel_UnknownOrderID_NoError(t *testing.T) {
	s := NewState()

	// cancel id
	_, _, err := Apply(s, Command{Type: CommandCancel, OrderID: "7373636"})

	if err != nil {
		t.Errorf("Expected no error when cancelling unknown ID, got %v", err)
	}
}

// applying identical sequence of commands to two separate states must give identical book state result
func TestApply_DeterministicAcrossIndependentRuns(t *testing.T) {
	state1 := NewState()
	state2 := NewState()

	commands := []Command{
		{Type: CommandSubmit, ClientOrderID: "1", Side: Buy, PriceTicks: 100, Quantity: 10},
		{Type: CommandSubmit, ClientOrderID: "2", Side: Sell, PriceTicks: 110, Quantity: 5},
		{Type: CommandSubmit, ClientOrderID: "3", Side: Buy, PriceTicks: 115, Quantity: 15},
		{Type: CommandCancel, OrderID: "1"},
		{Type: CommandSubmit, ClientOrderID: "4", Side: Sell, PriceTicks: 100, Quantity: 50},
	}

	for _, cmd := range commands {
		_, trades1, err1 := Apply(state1, cmd)
		_, trades2, err2 := Apply(state2, cmd)

		if err1 != nil || err2 != nil {
			t.Fatal("unexpected error")
		}

		if len(trades1) != len(trades2) {
			t.Fatalf("trade count diverged: %d vs %d", len(trades1), len(trades2))
		}

		// check contents ignore ID and timestamp
		for i := range trades1 {
			if trades1[i].PriceTicks != trades2[i].PriceTicks ||
				trades1[i].Quantity != trades2[i].Quantity ||
				trades1[i].RestingOrderID != trades2[i].RestingOrderID ||
				trades1[i].AggressorOrderID != trades2[i].AggressorOrderID {
				t.Fatalf("trade streams diverged at index %d", i)
			}
		}
	}

	if !reflect.DeepEqual(state1, state2) {
		t.Fatal("states diverged")
	}
}
