package indexer

import (
	"fmt"
	"math/big"
	"strings"

	"eth-defi-indexer/internal/store"

	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
)

// The indexed addresses and tuples match OrderFulfilled in the verified Seaport 1.6 ABI.
var seaportFulfilled = func() abi.Event {
	parsed, err := abi.JSON(strings.NewReader(`[
	  {"type":"event","name":"OrderFulfilled","inputs":[
	    {"name":"orderHash","type":"bytes32"},
	    {"name":"offerer","type":"address","indexed":true},
	    {"name":"zone","type":"address","indexed":true},
	    {"name":"recipient","type":"address"},
	    {"name":"offer","type":"tuple[]","components":[
	      {"name":"itemType","type":"uint8"},{"name":"token","type":"address"},
	      {"name":"identifier","type":"uint256"},{"name":"amount","type":"uint256"}
	    ]},
	    {"name":"consideration","type":"tuple[]","components":[
	      {"name":"itemType","type":"uint8"},{"name":"token","type":"address"},
	      {"name":"identifier","type":"uint256"},{"name":"amount","type":"uint256"},
	      {"name":"recipient","type":"address"}
	    ]}
	  ]}
	]`))
	if err != nil {
		panic(err)
	}
	return parsed.Events["OrderFulfilled"]
}()

var openSeaZone = common.HexToAddress("0x000056f7000000ece9003ca63978907a00ffd100")
var openSeaFee = common.HexToAddress("0x0000a26b00c1f0df003000390027140000faa719")

type seaportItem struct {
	ItemType   uint8
	Token      common.Address
	Identifier *big.Int
	Amount     *big.Int
}

type seaportReceived struct {
	ItemType   uint8
	Token      common.Address
	Identifier *big.Int
	Amount     *big.Int
	Recipient  common.Address
}

type seaportFill struct {
	OrderHash     [32]byte
	Recipient     common.Address
	Offer         []seaportItem
	Consideration []seaportReceived
}

type nftItem struct {
	Contract string `json:"contract"`
	TokenID  string `json:"tokenId"`
	Quantity string `json:"quantity"`
	Standard string `json:"standard"`
}

type orderSide struct {
	nfts  []nftItem
	token common.Address
	total big.Int
}

func (s *orderSide) add(kind uint8, token common.Address, id, amount *big.Int) bool {
	if amount.Sign() == 0 {
		return true
	}
	switch kind {
	case 0, 1: // Native ETH, ERC-20.
		if (kind == 0) != (token == (common.Address{})) || (s.total.Sign() != 0 && token != s.token) {
			return false
		}
		s.token = token
		s.total.Add(&s.total, amount)
	case 2, 3: // Resolved ERC-721 and ERC-1155 items.
		standard := "ERC-721"
		if kind == 3 {
			standard = "ERC-1155"
		}
		s.nfts = append(s.nfts, nftItem{lowerAddress(token), id.String(), amount.String(), standard})
	default:
		return false
	}
	return true
}

func (d *Decoder) decodeOpenSea(target contractTarget, lg types.Log, blockTime uint64) (store.Event, bool, error) {
	if len(lg.Topics) != 3 {
		return store.Event{}, false, fmt.Errorf("Seaport OrderFulfilled has %d topics", len(lg.Topics))
	}
	var fill seaportFill
	args := seaportFulfilled.Inputs.NonIndexed()
	values, err := args.Unpack(lg.Data)
	if err != nil {
		return store.Event{}, false, fmt.Errorf("unpack Seaport OrderFulfilled: %w", err)
	}
	if err := args.Copy(&fill, values); err != nil {
		return store.Event{}, false, fmt.Errorf("read Seaport OrderFulfilled: %w", err)
	}
	// Matched orders emit both legs with a zero recipient; do not double count them.
	if fill.Recipient == (common.Address{}) {
		return store.Event{}, false, nil
	}
	zone := common.BytesToAddress(lg.Topics[2].Bytes())
	fee := false
	var offered, wanted orderSide
	for _, item := range fill.Offer {
		if !offered.add(item.ItemType, item.Token, item.Identifier, item.Amount) {
			return store.Event{}, false, nil
		}
	}
	for _, item := range fill.Consideration {
		if !wanted.add(item.ItemType, item.Token, item.Identifier, item.Amount) {
			return store.Event{}, false, nil
		}
		fee = fee || (item.Recipient == openSeaFee && item.ItemType <= 1 && item.Amount.Sign() > 0)
	}
	if zone != openSeaZone && !fee {
		return store.Event{}, false, nil
	}

	var eventType string
	var payment *orderSide
	var nfts []nftItem
	switch {
	case len(offered.nfts) > 0 && offered.total.Sign() == 0 && len(wanted.nfts) == 0 && wanted.total.Sign() > 0:
		eventType, payment, nfts = "listing_sale", &wanted, offered.nfts
	case len(wanted.nfts) > 0 && len(offered.nfts) == 0 && offered.total.Sign() > 0 &&
		(wanted.total.Sign() == 0 || wanted.token == offered.token):
		// The bid amount already represents the gross sale; do not add consideration fees.
		eventType, payment, nfts = "offer_sale", &offered, wanted.nfts
	default:
		return store.Event{}, false, nil
	}

	event := baseEvent(target, lg, blockTime, "seaport_1_6", eventType)
	event.Actor, event.Counterparty = topicAddress(lg.Topics[1]), lowerAddress(fill.Recipient)
	currency := lowerAddress(payment.token)
	event.AmountRaw = payment.total.String()
	if payment.token == (common.Address{}) {
		event.AssetSymbol, event.Amount = "ETH", tokenAmount(&payment.total, 18)
	} else if asset, known := d.assets[currency]; known {
		event.AssetSymbol, event.Amount = asset.Symbol, tokenAmount(&payment.total, asset.Decimals)
	} else {
		event.AssetSymbol, _ = d.assetMeta(currency)
	}
	event.ReferenceSymbol, event.ReferenceAmount = event.AssetSymbol, event.Amount
	event.PayloadJSON = marshalPayload(map[string]any{
		"orderHash": common.Hash(fill.OrderHash).Hex(), "zone": lowerAddress(zone),
		"openSeaSignedZone": zone == openSeaZone, "openSeaFeeRecipient": fee,
		"paymentToken": currency, "nfts": nfts,
	})
	return event, true, nil
}
