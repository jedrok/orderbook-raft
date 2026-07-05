package orderbook

import (
	"fmt"
	"time"
)

type Side int

const (
	Buy Side = iota
	Sell
)

type Order struct {
	ClientOrderID string
	OrderID       string
	Side          Side
	PriceTicks    int64
	Quantity      int64
}

type Trade struct {
	ID               string
	RestingOrderID   string
	AggressorOrderID string
	PriceTicks       int64
	Quantity         int64
	TimestampUnixNs  int64
}

// command type enum
type CommandType int

const (
	CommandSubmit CommandType = iota
	CommandCancel
)

type Command struct {
	Type          CommandType
	ClientOrderID string
	OrderID       string
	Side          Side
	PriceTicks    int64
	Quantity      int64
}

type State struct {
	Bids               map[int64][]Order
	Asks               map[int64][]Order
	SeenClientOrderIDs map[string]string
	NewOrderID         uint64
}

func NewState() *State {

	return &State{
		Bids:               make(map[int64][]Order),
		Asks:               make(map[int64][]Order),
		SeenClientOrderIDs: make(map[string]string),
		NewOrderID:         1,
	}

}

func Apply(s *State, cmd Command) (*State, []Trade, error) {

	if cmd.Type == CommandCancel {
		// find and remove from Asks
		for price, orders := range s.Asks {
			for i, order := range orders {
				if order.OrderID == cmd.OrderID {
					s.Asks[price] = append(orders[:i], orders[i+1:]...)
					if len(s.Asks[price]) == 0 {
						delete(s.Asks, price)
					}
					return s, nil, nil
				}
			}
		}
		// find and remove from Bids
		for price, orders := range s.Bids {
			for i, order := range orders {
				if order.OrderID == cmd.OrderID {
					s.Bids[price] = append(orders[:i], orders[i+1:]...)
					if len(s.Bids[price]) == 0 {
						delete(s.Bids, price)
					}
					return s, nil, nil
				}
			}
		}

		return s, nil, nil
	}

	// check for duplicate orders
	if _, ok := s.SeenClientOrderIDs[cmd.ClientOrderID]; ok {
		return s, nil, nil
	}

	// assign the order a new order id
	AssignedOrderID := s.NewOrderID
	s.NewOrderID++ // increment for unique order id on next submissions

	incoming := Order{
		ClientOrderID: cmd.ClientOrderID,
		OrderID:       fmt.Sprintf("%d", AssignedOrderID),
		Side:          cmd.Side,
		PriceTicks:    cmd.PriceTicks,
		Quantity:      cmd.Quantity,
	}

	var trades []Trade

	// match orders
	for incoming.Quantity > 0 {
		if incoming.Side == Buy {

			bestAskPrice, ok := BestAsk(s.Asks)

			if !ok || incoming.PriceTicks < bestAskPrice {
				break
			}

			// match if within the price level
			resting := &s.Asks[bestAskPrice][0]

			// calc matched qty
			matchedQty := incoming.Quantity
			if resting.Quantity < matchedQty {
				matchedQty = resting.Quantity
			}

			// create the trade
			trade := Trade{
				ID:               fmt.Sprintf("t-%d", time.Now().UnixNano()),
				RestingOrderID:   resting.OrderID,
				AggressorOrderID: incoming.OrderID,
				PriceTicks:       bestAskPrice, // price of resting order
				Quantity:         matchedQty,
				TimestampUnixNs:  time.Now().UnixNano(),
			}

			trades = append(trades, trade)

			incoming.Quantity -= matchedQty
			resting.Quantity -= matchedQty

			// if resting order is filled pop it from the front
			if resting.Quantity == 0 {
				s.Asks[bestAskPrice] = s.Asks[bestAskPrice][1:]

				// remov empty price levels to keep BestAsk efficient
				if len(s.Asks[bestAskPrice]) == 0 {
					delete(s.Asks, bestAskPrice)
				}
			}

		} else {

			// find best buyer
			bestBidPrice, ok := BestBid(s.Bids)

			if !ok || incoming.PriceTicks > bestBidPrice {
				break
			}

			resting := &s.Bids[bestBidPrice][0]

			matchedQty := incoming.Quantity
			if resting.Quantity < matchedQty {
				matchedQty = resting.Quantity
			}

			trade := Trade{
				ID:               fmt.Sprintf("t-%d", time.Now().UnixNano()),
				RestingOrderID:   resting.OrderID,
				AggressorOrderID: incoming.OrderID,
				PriceTicks:       bestBidPrice, // price of resting order
				Quantity:         matchedQty,
				TimestampUnixNs:  time.Now().UnixNano(),
			}

			trades = append(trades, trade)

			incoming.Quantity -= matchedQty
			resting.Quantity -= matchedQty

			// if resting order is filled pop from the front
			if resting.Quantity == 0 {
				s.Bids[bestBidPrice] = s.Bids[bestBidPrice][1:]

				// remove price levels to keep BestBid efficient
				if len(s.Bids[bestBidPrice]) == 0 {
					delete(s.Bids, bestBidPrice)
				}
			}
		}
	}

	// put remaining qty on the order book
	if incoming.Quantity > 0 {
		if incoming.Side == Buy {
			s.Bids[incoming.PriceTicks] = append(s.Bids[incoming.PriceTicks], incoming)
		} else {
			s.Asks[incoming.PriceTicks] = append(s.Asks[incoming.PriceTicks], incoming)
		}
	}

	// mark the order as seen
	s.SeenClientOrderIDs[incoming.ClientOrderID] = incoming.OrderID

	return s, trades, nil
}

// get lowest resting ask price which incoming buy order will match against first
func BestAsk(asks map[int64][]Order) (int64, bool) {
	var minPrice int64
	found := false
	for price := range asks {
		if !found {
			minPrice = price
			found = true
			continue
		}
		if price < minPrice {
			minPrice = price
		}
	}
	if !found {
		return 0, false
	}
	return minPrice, true
}

// get highest resting bid price which incoming sell order will match against first
func BestBid(bids map[int64][]Order) (int64, bool) {
	var maxPrice int64
	found := false
	for price := range bids {
		if !found {
			maxPrice = price
			found = true
			continue
		}
		if price > maxPrice {
			maxPrice = price
		}
	}
	if !found {
		// empty map
		return 0, false
	}

	return maxPrice, true
}
