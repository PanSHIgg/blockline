package indexer

import (
	"encoding/json"
	"fmt"
	"math/big"
	"strings"

	"eth-defi-indexer/internal/config"
	"eth-defi-indexer/internal/store"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
)

var eventSignatures = map[string]string{
	"transfer":         "Transfer(address,address,uint256)",
	"uniswap_v2_swap":  "Swap(address,uint256,uint256,uint256,uint256,address)",
	"uniswap_v3_swap":  "Swap(address,address,int256,int256,uint160,uint128,int24)",
	"aave_supply":      "Supply(address,address,address,uint256,uint16)",
	"aave_withdraw":    "Withdraw(address,address,address,uint256)",
	"aave_borrow":      "Borrow(address,address,address,uint256,uint8,uint256,uint16)",
	"aave_repay":       "Repay(address,address,address,uint256,bool)",
	"aave_liquidation": "LiquidationCall(address,address,address,uint256,uint256,address,bool)",
}

var eventTopics = func() map[string]common.Hash {
	result := make(map[string]common.Hash, len(eventSignatures))
	for name, signature := range eventSignatures {
		result[name] = crypto.Keccak256Hash([]byte(signature))
	}
	return result
}()

type contractTarget struct {
	project  config.ProjectConfig
	contract config.ContractConfig
}

type Decoder struct {
	targets map[string]contractTarget
	assets  map[string]config.AssetConfig
}

func NewDecoder(cfg *config.Config) *Decoder {
	d := &Decoder{
		targets: make(map[string]contractTarget),
		assets:  make(map[string]config.AssetConfig),
	}
	for _, project := range cfg.Projects {
		for _, contract := range project.Contracts {
			d.targets[config.NormalizeAddress(contract.Address)] = contractTarget{project: project, contract: contract}
		}
	}
	for _, asset := range cfg.Assets {
		d.assets[config.NormalizeAddress(asset.Address)] = asset
	}
	return d
}

func logTargets(projects []config.ProjectConfig) ([]common.Address, []common.Hash) {
	var addresses []common.Address
	var topics []common.Hash
	seen := map[common.Hash]bool{}
	for _, project := range projects {
		for _, contract := range project.Contracts {
			addresses = append(addresses, common.HexToAddress(contract.Address))
			for _, topic := range topicsForKind(contract.Kind) {
				if !seen[topic] {
					seen[topic] = true
					topics = append(topics, topic)
				}
			}
		}
	}
	return addresses, topics
}

func topicsForKind(kind string) []common.Hash {
	switch kind {
	case config.KindERC20:
		return []common.Hash{eventTopics["transfer"]}
	case config.KindUniswapV2Pool:
		return []common.Hash{eventTopics["uniswap_v2_swap"]}
	case config.KindUniswapV3Pool:
		return []common.Hash{eventTopics["uniswap_v3_swap"]}
	case config.KindAaveV3Pool:
		return []common.Hash{eventTopics["aave_supply"], eventTopics["aave_withdraw"], eventTopics["aave_borrow"],
			eventTopics["aave_repay"], eventTopics["aave_liquidation"]}
	case config.KindOpenSea:
		return []common.Hash{seaportFulfilled.ID}
	default:
		topics := make([]common.Hash, 0, len(gondiEvents[kind]))
		for topic := range gondiEvents[kind] {
			topics = append(topics, topic)
		}
		return topics
	}
}

func EventTopic(name string) common.Hash {
	return eventTopics[name]
}

func (d *Decoder) Decode(lg types.Log, blockTime uint64) (store.Event, bool, error) {
	target, ok := d.targets[config.NormalizeAddress(lg.Address.Hex())]
	if !ok || len(lg.Topics) == 0 {
		return store.Event{}, false, nil
	}
	if gondiEvents[target.contract.Kind] != nil {
		return d.decodeGondi(target, lg, blockTime)
	}
	if target.contract.Kind == config.KindOpenSea {
		if lg.Topics[0] != seaportFulfilled.ID {
			return store.Event{}, false, nil
		}
		return d.decodeOpenSea(target, lg, blockTime)
	}

	var event store.Event
	var err error
	switch lg.Topics[0] {
	case eventTopics["transfer"]:
		if target.contract.Kind != config.KindERC20 {
			return store.Event{}, false, nil
		}
		event, err = d.decodeERC20Transfer(target, lg, blockTime)
	case eventTopics["uniswap_v2_swap"]:
		if target.contract.Kind != config.KindUniswapV2Pool {
			return store.Event{}, false, nil
		}
		event, err = d.decodeUniswapV2Swap(target, lg, blockTime)
	case eventTopics["uniswap_v3_swap"]:
		if target.contract.Kind != config.KindUniswapV3Pool {
			return store.Event{}, false, nil
		}
		event, err = d.decodeUniswapV3Swap(target, lg, blockTime)
	case eventTopics["aave_supply"], eventTopics["aave_withdraw"], eventTopics["aave_borrow"], eventTopics["aave_repay"], eventTopics["aave_liquidation"]:
		if target.contract.Kind != config.KindAaveV3Pool {
			return store.Event{}, false, nil
		}
		event, err = d.decodeAaveEvent(target, lg, blockTime)
	default:
		return store.Event{}, false, nil
	}
	if err != nil {
		return store.Event{}, true, err
	}
	return event, true, nil
}

func baseEvent(target contractTarget, lg types.Log, blockTime uint64, protocol, eventType string) store.Event {
	return store.Event{
		ProjectID:       target.project.ID,
		ContractAddress: config.NormalizeAddress(lg.Address.Hex()),
		Protocol:        protocol,
		EventType:       eventType,
		BlockNumber:     lg.BlockNumber,
		BlockTime:       blockTime,
		TxHash:          strings.ToLower(lg.TxHash.Hex()),
		LogIndex:        lg.Index,
		PayloadJSON:     `{}`,
	}
}

func (d *Decoder) decodeERC20Transfer(target contractTarget, lg types.Log, blockTime uint64) (store.Event, error) {
	if len(lg.Topics) < 3 {
		return store.Event{}, fmt.Errorf("transfer log has %d topics", len(lg.Topics))
	}
	amount := uint256Word(lg.Data, 0)
	if amount == nil {
		return store.Event{}, fmt.Errorf("transfer log data too short: %d bytes", len(lg.Data))
	}
	decimals := target.contract.Decimals
	event := baseEvent(target, lg, blockTime, "erc20", "transfer")
	event.Actor = topicAddress(lg.Topics[1])
	event.Counterparty = topicAddress(lg.Topics[2])
	event.AssetSymbol = target.contract.Symbol
	event.AmountRaw = amount.String()
	event.Amount = tokenAmount(amount, decimals)
	event.ReferenceAmount = event.Amount
	event.ReferenceSymbol = target.contract.Symbol
	event.PayloadJSON = marshalPayload(map[string]any{
		"decimals": decimals,
	})
	return event, nil
}

func (d *Decoder) decodeUniswapV2Swap(target contractTarget, lg types.Log, blockTime uint64) (store.Event, error) {
	if len(lg.Topics) < 3 {
		return store.Event{}, fmt.Errorf("uniswap v2 swap log has %d topics", len(lg.Topics))
	}
	amount0In := uint256Word(lg.Data, 0)
	amount1In := uint256Word(lg.Data, 1)
	amount0Out := uint256Word(lg.Data, 2)
	amount1Out := uint256Word(lg.Data, 3)
	if amount0In == nil || amount1In == nil || amount0Out == nil || amount1Out == nil {
		return store.Event{}, fmt.Errorf("uniswap v2 swap data too short: %d bytes", len(lg.Data))
	}
	token0Total := new(big.Int).Add(amount0In, amount0Out)
	token1Total := new(big.Int).Add(amount1In, amount1Out)
	token0Amount := tokenAmount(token0Total, target.contract.Token0.Decimals)
	token1Amount := tokenAmount(token1Total, target.contract.Token1.Decimals)
	referenceAmount, referenceSymbol := stableReference(token0Amount, target.contract.Token0.Symbol, token1Amount, target.contract.Token1.Symbol)

	event := baseEvent(target, lg, blockTime, "uniswap_v2", "swap")
	event.Actor = topicAddress(lg.Topics[1])
	event.Counterparty = topicAddress(lg.Topics[2])
	event.Token0Symbol = target.contract.Token0.Symbol
	event.Token0Amount = token0Amount
	event.Token1Symbol = target.contract.Token1.Symbol
	event.Token1Amount = token1Amount
	event.ReferenceAmount = referenceAmount
	event.ReferenceSymbol = referenceSymbol
	event.PayloadJSON = marshalPayload(map[string]any{
		"amount0In":  amount0In.String(),
		"amount1In":  amount1In.String(),
		"amount0Out": amount0Out.String(),
		"amount1Out": amount1Out.String(),
		"poolLabel":  target.contract.Label,
	})
	return event, nil
}

func (d *Decoder) decodeUniswapV3Swap(target contractTarget, lg types.Log, blockTime uint64) (store.Event, error) {
	if len(lg.Topics) < 3 {
		return store.Event{}, fmt.Errorf("uniswap v3 swap log has %d topics", len(lg.Topics))
	}
	amount0 := int256Word(lg.Data, 0)
	amount1 := int256Word(lg.Data, 1)
	if amount0 == nil || amount1 == nil {
		return store.Event{}, fmt.Errorf("uniswap v3 swap data too short: %d bytes", len(lg.Data))
	}
	abs0 := new(big.Int).Abs(amount0)
	abs1 := new(big.Int).Abs(amount1)
	token0Amount := tokenAmount(abs0, target.contract.Token0.Decimals)
	token1Amount := tokenAmount(abs1, target.contract.Token1.Decimals)
	referenceAmount, referenceSymbol := stableReference(token0Amount, target.contract.Token0.Symbol, token1Amount, target.contract.Token1.Symbol)

	event := baseEvent(target, lg, blockTime, "uniswap_v3", "swap")
	event.Actor = topicAddress(lg.Topics[1])
	event.Counterparty = topicAddress(lg.Topics[2])
	event.Token0Symbol = target.contract.Token0.Symbol
	event.Token0Amount = token0Amount
	event.Token1Symbol = target.contract.Token1.Symbol
	event.Token1Amount = token1Amount
	event.ReferenceAmount = referenceAmount
	event.ReferenceSymbol = referenceSymbol
	event.PayloadJSON = marshalPayload(map[string]any{
		"amount0":   amount0.String(),
		"amount1":   amount1.String(),
		"poolLabel": target.contract.Label,
	})
	return event, nil
}

func (d *Decoder) decodeAaveEvent(target contractTarget, lg types.Log, blockTime uint64) (store.Event, error) {
	if len(lg.Topics) < 4 {
		return store.Event{}, fmt.Errorf("aave log has %d topics", len(lg.Topics))
	}
	topic0 := lg.Topics[0]
	eventType := ""
	protocol := "aave_v3"
	reserveTopicIndex := 1
	userTopicIndex := 2
	counterpartyTopicIndex := 3
	amountWordIndex := 0
	userInData := false

	switch topic0 {
	case eventTopics["aave_supply"]:
		eventType = "supply"
		userInData = true
		counterpartyTopicIndex = 2 // onBehalfOf; topic3 is referralCode
		amountWordIndex = 1
	case eventTopics["aave_borrow"]:
		eventType = "borrow"
		userInData = true
		counterpartyTopicIndex = 2 // onBehalfOf; topic3 is referralCode
		amountWordIndex = 1
	case eventTopics["aave_withdraw"]:
		eventType = "withdraw"
		amountWordIndex = 0
	case eventTopics["aave_repay"]:
		eventType = "repay"
		amountWordIndex = 0
	case eventTopics["aave_liquidation"]:
		eventType = "liquidation"
		reserveTopicIndex = 2 // debt asset is the amount unit; collateral asset is topic1
		userTopicIndex = 3
		counterpartyTopicIndex = -1 // liquidator is in data
		amountWordIndex = 0
	default:
		return store.Event{}, fmt.Errorf("unsupported aave topic %s", topic0.Hex())
	}

	amount := uint256Word(lg.Data, amountWordIndex)
	if amount == nil {
		return store.Event{}, fmt.Errorf("aave %s data too short: %d bytes", eventType, len(lg.Data))
	}
	reserveAddress := topicAddress(lg.Topics[reserveTopicIndex])
	assetSymbol, decimals := d.assetMeta(reserveAddress)
	event := baseEvent(target, lg, blockTime, protocol, eventType)

	if userInData {
		userWord := addressWord(lg.Data, 0)
		if userWord == "" {
			return store.Event{}, fmt.Errorf("aave %s user data missing", eventType)
		}
		event.Actor = userWord
	} else {
		event.Actor = topicAddress(lg.Topics[userTopicIndex])
	}
	if counterpartyTopicIndex >= 0 {
		event.Counterparty = topicAddress(lg.Topics[counterpartyTopicIndex])
	}

	payload := map[string]any{
		"reserve":  reserveAddress,
		"decimals": decimals,
	}
	if eventType == "liquidation" {
		liquidator := addressWord(lg.Data, 2)
		collateralAmount := uint256Word(lg.Data, 1)
		event.Counterparty = liquidator
		payload["collateralAsset"] = topicAddress(lg.Topics[1])
		if collateralAmount != nil {
			payload["liquidatedCollateralAmount"] = collateralAmount.String()
		}
	}
	if eventType == "borrow" {
		if mode := uint256Word(lg.Data, 2); mode != nil {
			payload["interestRateMode"] = mode.String()
		}
		if rate := uint256Word(lg.Data, 3); rate != nil {
			payload["borrowRate"] = rate.String()
		}
	}

	event.AssetSymbol = assetSymbol
	event.AmountRaw = amount.String()
	event.Amount = tokenAmount(amount, decimals)
	event.ReferenceAmount = event.Amount
	event.ReferenceSymbol = assetSymbol
	event.PayloadJSON = marshalPayload(payload)
	return event, nil
}

func (d *Decoder) assetMeta(address string) (string, int) {
	asset, ok := d.assets[config.NormalizeAddress(address)]
	if !ok {
		short := address
		if len(short) > 10 {
			short = short[:10]
		}
		return "UNKNOWN-" + short, 18
	}
	return asset.Symbol, asset.Decimals
}

func topicAddress(topic common.Hash) string {
	return strings.ToLower(common.BytesToAddress(topic.Bytes()).Hex())
}

func addressWord(data []byte, index int) string {
	word := wordAt(data, index)
	if word == nil {
		return ""
	}
	return strings.ToLower(common.BytesToAddress(word).Hex())
}

func wordAt(data []byte, index int) []byte {
	start := index * 32
	end := start + 32
	if index < 0 || start < 0 || end > len(data) {
		return nil
	}
	return data[start:end]
}

func uint256Word(data []byte, index int) *big.Int {
	word := wordAt(data, index)
	if word == nil {
		return nil
	}
	return new(big.Int).SetBytes(word)
}

func int256Word(data []byte, index int) *big.Int {
	value := uint256Word(data, index)
	if value == nil {
		return nil
	}
	if value.Bit(255) == 1 {
		two256 := new(big.Int).Lsh(big.NewInt(1), 256)
		value = new(big.Int).Sub(value, two256)
	}
	return value
}

func tokenAmount(amount *big.Int, decimals int) float64 {
	if amount == nil {
		return 0
	}
	if decimals < 0 {
		decimals = 0
	}
	numerator := new(big.Float).SetPrec(256).SetInt(amount)
	denominatorInt := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(decimals)), nil)
	denominator := new(big.Float).SetPrec(256).SetInt(denominatorInt)
	quotient := new(big.Float).SetPrec(256).Quo(numerator, denominator)
	value, _ := quotient.Float64()
	return value
}

func stableReference(amount0 float64, symbol0 string, amount1 float64, symbol1 string) (float64, string) {
	if isStable(symbol0) {
		return amount0, symbol0
	}
	if isStable(symbol1) {
		return amount1, symbol1
	}
	return amount0, symbol0
}

func isStable(symbol string) bool {
	switch strings.ToUpper(symbol) {
	case "USDC", "USDT", "DAI", "USDS", "PYUSD":
		return true
	default:
		return false
	}
}

func marshalPayload(payload map[string]any) string {
	b, err := json.Marshal(payload)
	if err != nil {
		return `{}`
	}
	return string(b)
}
