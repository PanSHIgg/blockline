package indexer

import (
	"encoding/json"
	"math/big"
	"testing"

	"eth-defi-indexer/internal/config"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
)

func TestDecodeOpenSeaOrderFulfilled(t *testing.T) {
	cfg, err := config.Load("../../configs/projects.json")
	if err != nil {
		t.Fatal(err)
	}
	d := NewDecoder(cfg)
	contract := common.HexToAddress("0x0000000000000068F116a894984e2DB1123eB395")
	weth := common.HexToAddress("0xC02aaA39b223FE8D0A0e5C4F27eAD9083C756Cc2")
	nft := common.HexToAddress("0xa342f5d851e866e18ff98f351f2c6637f4478db5")
	offerer := common.HexToAddress("0xc09be9ae2718423b54039f151262762e7204356c")
	recipient := common.HexToAddress("0x50b07b2451363bb8811d768aa903ec0b28407782")
	tokenID, _ := new(big.Int).SetString("93539746106169265185984122850742147987924040810729814653747710597909855602688", 10)
	orderHash := common.HexToHash("0xabcd")
	topic := common.HexToHash("0x9d9af8e38d66c62e2c12f0225249fd9d721c54b83f48d9352c97c6cacdcb6f31")
	if seaportFulfilled.ID != topic {
		t.Fatalf("OrderFulfilled topic = %s, want verified topic %s", seaportFulfilled.ID, topic)
	}
	listing := []seaportItem{{3, nft, tokenID, big.NewInt(98)}}
	listingPayment := []seaportReceived{
		{0, common.Address{}, big.NewInt(0), big.NewInt(9_212_000_000_000_000), offerer},
		{0, common.Address{}, big.NewInt(0), big.NewInt(98_000_000_000_000), openSeaFee},
		{0, common.Address{}, big.NewInt(0), big.NewInt(490_000_000_000_000), common.HexToAddress("0xabc")},
	}
	bid := []seaportItem{{1, weth, big.NewInt(0), big.NewInt(2_300_000_000_000_000)}}
	bidConsideration := []seaportReceived{
		{3, nft, tokenID, big.NewInt(98), offerer},
		{1, weth, big.NewInt(0), big.NewInt(23_000_000_000_000), openSeaFee},
	}
	otherMarketplace := append([]seaportReceived(nil), listingPayment...)
	otherMarketplace[1].Recipient = common.HexToAddress("0x123")
	for _, tc := range []struct {
		name, sale, symbol, raw string
		amount                  float64
		zone, recipient         common.Address
		offer                   []seaportItem
		consideration           []seaportReceived
	}{
		{"listing uses all ETH payouts", "listing_sale", "ETH", "9800000000000000", .0098, common.Address{}, recipient, listing, listingPayment},
		{"bid does not add fee to gross", "offer_sale", "WETH", "2300000000000000", .0023, openSeaZone, recipient, bid, bidConsideration},
		{"signed zone without fee", "listing_sale", "ETH", "9800000000000000", .0098, openSeaZone, recipient, listing, otherMarketplace},
		{"unattributed Seaport order", "", "", "", 0, common.Address{}, recipient, listing, otherMarketplace},
		{"matched order leg", "", "", "", 0, openSeaZone, common.Address{}, listing, listingPayment},
		{"not a paid NFT sale", "", "", "", 0, openSeaZone, recipient, listing, bidConsideration},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data, err := seaportFulfilled.Inputs.NonIndexed().Pack(orderHash, tc.recipient, tc.offer, tc.consideration)
			if err != nil {
				t.Fatal(err)
			}
			got, matched, err := d.Decode(types.Log{
				Address: contract, Topics: []common.Hash{topic, common.BytesToHash(offerer[:]), common.BytesToHash(tc.zone[:])},
				Data: data,
			}, 1)
			if err != nil || matched != (tc.sale != "") {
				t.Fatalf("unexpected recognition: matched=%v error=%v", matched, err)
			}
			if !matched {
				return
			}
			if got.EventType != tc.sale || got.ProjectID != "opensea" || got.ReferenceSymbol != tc.symbol ||
				got.ReferenceAmount != tc.amount || got.AmountRaw != tc.raw || got.Counterparty != lowerAddress(recipient) {
				t.Fatalf("wrong normalized sale: %+v", got)
			}
			var payload struct {
				OrderHash string    `json:"orderHash"`
				NFTs      []nftItem `json:"nfts"`
			}
			if err := json.Unmarshal([]byte(got.PayloadJSON), &payload); err != nil || payload.OrderHash != orderHash.Hex() ||
				len(payload.NFTs) != 1 || payload.NFTs[0] != (nftItem{lowerAddress(nft), tokenID.String(), "98", "ERC-1155"}) {
				t.Fatalf("wrong NFT payload: %+v, %v", payload, err)
			}
		})
	}
}
