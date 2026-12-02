package config

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/ethereum/go-ethereum/common"
)

const (
	KindERC20         = "erc20"
	KindUniswapV2Pool = "uniswap_v2_pool"
	KindUniswapV3Pool = "uniswap_v3_pool"
	KindAaveV3Pool    = "aave_v3_pool"
	KindGondiV31      = "gondi_v31"
	KindGondiV32      = "gondi_v32"
	KindOpenSea       = "opensea_seaport"
)

type Config struct {
	Chain    ChainConfig     `json:"chain"`
	Projects []ProjectConfig `json:"projects"`
	Assets   []AssetConfig   `json:"assets"`
}

type ChainConfig struct {
	ChainID                  int64  `json:"chainId"`
	StartBlock               uint64 `json:"startBlock"`
	InitialLookbackBlocks    uint64 `json:"initialLookbackBlocks"`
	Confirmations            uint64 `json:"confirmations"`
	BatchSize                uint64 `json:"batchSize"`
	PollIntervalSeconds      int    `json:"pollIntervalSeconds"`
	RequestTimeoutSeconds    int    `json:"requestTimeoutSeconds"`
	RequestDelayMilliseconds int    `json:"requestDelayMilliseconds"`
}

type ProjectConfig struct {
	ID        string           `json:"id"`
	Name      string           `json:"name"`
	Category  string           `json:"category"`
	Color     string           `json:"color"`
	Contracts []ContractConfig `json:"contracts"`
}

type ContractConfig struct {
	Address  string      `json:"address"`
	Kind     string      `json:"kind"`
	Label    string      `json:"label"`
	Symbol   string      `json:"symbol,omitempty"`
	Decimals int         `json:"decimals,omitempty"`
	Token0   TokenConfig `json:"token0,omitempty"`
	Token1   TokenConfig `json:"token1,omitempty"`
}

func (p ProjectConfig) TracksCoverage() bool {
	return p.Category == "nft_lending" || p.Category == "nft_marketplace"
}

type TokenConfig struct {
	Address  string `json:"address"`
	Symbol   string `json:"symbol"`
	Decimals int    `json:"decimals"`
}

type AssetConfig struct {
	Address  string `json:"address"`
	Symbol   string `json:"symbol"`
	Decimals int    `json:"decimals"`
}

func Load(path string) (*Config, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}
	var cfg Config
	if err := json.Unmarshal(b, &cfg); err != nil {
		return nil, fmt.Errorf("parse config %s: %w", path, err)
	}
	cfg.applyDefaults()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

func (c *Config) applyDefaults() {
	if c.Chain.InitialLookbackBlocks == 0 {
		c.Chain.InitialLookbackBlocks = 500
	}
	if c.Chain.Confirmations == 0 {
		c.Chain.Confirmations = 12
	}
	if c.Chain.BatchSize == 0 {
		c.Chain.BatchSize = 8
	}
	if c.Chain.PollIntervalSeconds == 0 {
		c.Chain.PollIntervalSeconds = 15
	}
	if c.Chain.RequestTimeoutSeconds == 0 {
		c.Chain.RequestTimeoutSeconds = 20
	}
	if c.Chain.RequestDelayMilliseconds == 0 {
		c.Chain.RequestDelayMilliseconds = 80
	}
}

func (c *Config) Validate() error {
	if c.Chain.ChainID == 0 {
		return fmt.Errorf("chain.chainId is required")
	}
	if len(c.Projects) == 0 {
		return fmt.Errorf("at least one project is required")
	}
	seenProjects := map[string]bool{}
	seenContracts := map[string]bool{}
	for _, p := range c.Projects {
		if p.ID == "" || p.Name == "" {
			return fmt.Errorf("project id and name are required")
		}
		if seenProjects[p.ID] {
			return fmt.Errorf("duplicate project id %q", p.ID)
		}
		seenProjects[p.ID] = true
		if len(p.Contracts) == 0 {
			return fmt.Errorf("project %q has no contracts", p.ID)
		}
		for _, contract := range p.Contracts {
			if !common.IsHexAddress(contract.Address) {
				return fmt.Errorf("project %q has invalid contract address %q", p.ID, contract.Address)
			}
			if !validKind(contract.Kind) {
				return fmt.Errorf("project %q contract %s has unsupported kind %q", p.ID, contract.Address, contract.Kind)
			}
			key := strings.ToLower(contract.Address)
			if seenContracts[key] {
				return fmt.Errorf("duplicate contract address %s", contract.Address)
			}
			seenContracts[key] = true
			if contract.Kind == KindERC20 && contract.Symbol == "" {
				return fmt.Errorf("erc20 contract %s requires symbol", contract.Address)
			}
			if (contract.Kind == KindUniswapV2Pool || contract.Kind == KindUniswapV3Pool) && (contract.Token0.Symbol == "" || contract.Token1.Symbol == "") {
				return fmt.Errorf("pool contract %s requires token0/token1 metadata", contract.Address)
			}
		}
	}
	for _, asset := range c.Assets {
		if !common.IsHexAddress(asset.Address) {
			return fmt.Errorf("invalid known asset address %q", asset.Address)
		}
	}
	return nil
}

func validKind(kind string) bool {
	switch kind {
	case KindERC20, KindUniswapV2Pool, KindUniswapV3Pool, KindAaveV3Pool, KindGondiV31, KindGondiV32, KindOpenSea:
		return true
	default:
		return false
	}
}

func NormalizeAddress(address string) string {
	if !common.IsHexAddress(address) {
		return strings.ToLower(address)
	}
	return strings.ToLower(common.HexToAddress(address).Hex())
}

func (c *Config) AssetByAddress(address string) (AssetConfig, bool) {
	key := NormalizeAddress(address)
	for _, asset := range c.Assets {
		if NormalizeAddress(asset.Address) == key {
			return asset, true
		}
	}
	return AssetConfig{}, false
}
