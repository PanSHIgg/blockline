package indexer

import (
	"encoding/json"
	"math/big"
	"reflect"
	"testing"

	"eth-defi-indexer/internal/config"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
)

func TestGondiOriginationsAndRepaymentUnits(t *testing.T) {
	cfg, err := config.Load("../../configs/projects.json")
	if err != nil {
		t.Fatal(err)
	}
	cfg.Projects = []config.ProjectConfig{{
		ID: "gondi", Category: "nft_lending",
		Contracts: []config.ContractConfig{
			{Kind: config.KindGondiV31, Address: "0xf41B389E0C1950dc0B16C9498eaE77131CC08A56"},
			{Kind: config.KindGondiV32, Address: "0xE365fF3cad44d19cb7aBa81df8ffd6818A66Ac0a"},
		},
	}}
	d := NewDecoder(cfg)
	for _, project := range cfg.Projects {
		if project.ID != "gondi" {
			continue
		}
		for _, contract := range project.Contracts {
			t.Run(contract.Kind, func(t *testing.T) {
				for topic, event := range gondiEvents[contract.Kind] {
					switch event.Name {
					case "LoanEmitted":
						loan := reflect.New(event.Inputs[2].Type.GetType()).Elem()
						for i := 0; i < loan.NumField(); i++ {
							if loan.Field(i).Type() == reflect.TypeFor[*big.Int]() {
								loan.Field(i).Set(reflect.ValueOf(big.NewInt(0)))
							}
						}
						loan.FieldByName("Borrower").Set(reflect.ValueOf(common.HexToAddress("0xc0ffee")))
						loan.FieldByName("NftCollateralAddress").Set(reflect.ValueOf(common.HexToAddress("0xc011ec7")))
						loan.FieldByName("NftCollateralTokenId").Set(reflect.ValueOf(big.NewInt(926)))
						loan.FieldByName("PrincipalAddress").Set(reflect.ValueOf(common.HexToAddress("0xC02aaA39b223FE8D0A0e5C4F27eAD9083C756Cc2")))
						loan.FieldByName("PrincipalAmount").Set(reflect.ValueOf(big.NewInt(2e18)))
						data, err := event.Inputs.Pack(big.NewInt(7), []*big.Int{big.NewInt(3)}, loan.Interface(), big.NewInt(0))
						if err != nil {
							t.Fatal(err)
						}
						row, ok, err := d.Decode(types.Log{Address: common.HexToAddress(contract.Address), Topics: []common.Hash{topic}, Data: data}, 1)
						var payload map[string]any
						_ = json.Unmarshal([]byte(row.PayloadJSON), &payload)
						if err != nil || !ok || row.EventType != "loan_originated" || row.ReferenceSymbol != "WETH" ||
							row.ReferenceAmount != 2 || payload["loanId"] != "7" || payload["collateralTokenId"] != "926" {
							t.Fatalf("unexpected origination: %+v, %v", row, err)
						}
					case "LoanRepaid":
						data, err := event.Inputs.Pack(big.NewInt(7), big.NewInt(3e18), big.NewInt(0))
						if err != nil {
							t.Fatal(err)
						}
						row, ok, err := d.Decode(types.Log{Address: common.HexToAddress(contract.Address), Topics: []common.Hash{topic}, Data: data}, 1)
						if err != nil || !ok || row.EventType != "loan_repaid" || row.ReferenceSymbol != "" || row.AmountRaw != "3000000000000000000" {
							t.Fatalf("repayment should retain the raw amount without assuming currency: %+v, %v", row, err)
						}
					}
				}
			})
		}
	}
}
