package indexer

import (
	"math/big"
	"strings"
	"testing"

	"eth-defi-indexer/internal/config"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
)

func TestEventTopicHashes(t *testing.T) {
	expected := map[string]string{
		"transfer":         "0xddf252ad1be2c89b69c2b068fc378daa952ba7f163c4a11628f55a4df523b3ef",
		"uniswap_v2_swap":  "0xd78ad95fa46c994b6551d0da85fc275fe613ce37657fb8d5e3d130840159d822",
		"uniswap_v3_swap":  "0xc42079f94a6350d7e6235f29174924f928cc2ac818eb64fed8004e115fbcca67",
		"aave_supply":      "0x2b627736bca15cd5381dcf80b0bf11fd197d01a037c52b927a881a10fb73ba61",
		"aave_withdraw":    "0x3115d1449a7b732c986cba18244e897a450f61e1bb8d589cd2e69e6c8924f9f7",
		"aave_borrow":      "0xb3d084820fb1a9decffb176436bd02558d15fac9b0ddfed8c465bc7359d7dce0",
		"aave_repay":       "0xa534c8dbe71f871f9f3530e97a74601fea17b426cae02e1c5aee42c96c784051",
		"aave_liquidation": "0xe413a321e8681d831f4dbccbca790d2952b56f977908e45be37335533e005286",
	}
	for name, want := range expected {
		if got := EventTopic(name).Hex(); got != want {
			t.Fatalf("%s topic mismatch: got %s want %s", name, got, want)
		}
	}
}

func TestDecodeERC20Transfer(t *testing.T) {
	token := common.HexToAddress("0xA0b86991c6218b36c1d19D4a2e9Eb0cE3606eB48")
	from := common.HexToAddress("0x1111111111111111111111111111111111111111")
	to := common.HexToAddress("0x2222222222222222222222222222222222222222")
	cfg := testConfig(config.ContractConfig{
		Address: token.Hex(), Kind: config.KindERC20, Symbol: "USDC", Decimals: 6,
	})
	decoder := NewDecoder(cfg)
	lg := types.Log{
		Address: token,
		Topics: []common.Hash{
			EventTopic("transfer"),
			common.BytesToHash(from.Bytes()),
			common.BytesToHash(to.Bytes()),
		},
		Data:        common.LeftPadBytes(big.NewInt(2_500_000).Bytes(), 32),
		BlockNumber: 100,
		TxHash:      common.HexToHash("0xabc"),
		Index:       7,
	}
	event, recognized, err := decoder.Decode(lg, 1_700_000_000)
	if err != nil || !recognized {
		t.Fatalf("decode failed recognized=%v err=%v", recognized, err)
	}
	if event.Actor != fromHexLower(from) || event.Counterparty != fromHexLower(to) {
		t.Fatalf("bad addresses: actor=%s counterparty=%s", event.Actor, event.Counterparty)
	}
	if event.Amount != 2.5 || event.ReferenceAmount != 2.5 || event.ReferenceSymbol != "USDC" {
		t.Fatalf("bad amount normalization: %+v", event)
	}
}

func TestDecodeAaveSupply(t *testing.T) {
	pool := common.HexToAddress("0x87870Bca3F3fD6335C3F4ce8392D69350B4fA4E2")
	usdc := common.HexToAddress("0xA0b86991c6218b36c1d19D4a2e9Eb0cE3606eB48")
	user := common.HexToAddress("0x1111111111111111111111111111111111111111")
	onBehalf := common.HexToAddress("0x2222222222222222222222222222222222222222")
	cfg := testConfig(config.ContractConfig{Address: pool.Hex(), Kind: config.KindAaveV3Pool})
	decoder := NewDecoder(cfg)
	data := append(common.LeftPadBytes(user.Bytes(), 32), common.LeftPadBytes(big.NewInt(250_000_000).Bytes(), 32)...)
	lg := types.Log{
		Address: pool,
		Topics: []common.Hash{
			EventTopic("aave_supply"),
			common.BytesToHash(usdc.Bytes()),
			common.BytesToHash(onBehalf.Bytes()),
			common.BigToHash(big.NewInt(0)),
		},
		Data:        data,
		BlockNumber: 100,
		TxHash:      common.HexToHash("0xdef"),
		Index:       3,
	}
	event, recognized, err := decoder.Decode(lg, 1_700_000_000)
	if err != nil || !recognized {
		t.Fatalf("decode failed recognized=%v err=%v", recognized, err)
	}
	if event.EventType != "supply" || event.Actor != fromHexLower(user) || event.Counterparty != fromHexLower(onBehalf) {
		t.Fatalf("bad supply decode: %+v", event)
	}
	if event.AssetSymbol != "USDC" || event.Amount != 250 {
		t.Fatalf("bad aave amount: %+v", event)
	}
}

func testConfig(contract config.ContractConfig) *config.Config {
	return &config.Config{
		Projects: []config.ProjectConfig{{
			ID: "test", Name: "Test", Contracts: []config.ContractConfig{contract},
		}},
		Assets: []config.AssetConfig{{
			Address: "0xA0b86991c6218b36c1d19D4a2e9Eb0cE3606eB48", Symbol: "USDC", Decimals: 6,
		}},
	}
}

func fromHexLower(address common.Address) string {
	return strings.ToLower(address.Hex())
}
