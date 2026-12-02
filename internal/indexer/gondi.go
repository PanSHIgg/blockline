package indexer

import (
	"bytes"
	_ "embed"
	"fmt"
	"math/big"
	"reflect"
	"strings"

	"eth-defi-indexer/internal/config"
	"eth-defi-indexer/internal/store"
	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
)

// Verified event ABI subsets from the two Ethereum deployments listed in docs.gondi.xyz.
//
//go:embed gondi_v31.json
var gondiV31 []byte

//go:embed gondi_v32.json
var gondiV32 []byte

var gondiEvents = map[string]map[common.Hash]abi.Event{
	config.KindGondiV31: parseGondiEvents(gondiV31),
	config.KindGondiV32: parseGondiEvents(gondiV32),
}

var gondiEventTypes = map[string]string{
	"LoanEmitted":                 "loan_originated",
	"LoanRefinanced":              "loan_refinanced",
	"LoanRefinancedFromNewOffers": "loan_refinanced",
	"LoanRepaid":                  "loan_repaid",
	"LoanForeclosed":              "loan_foreclosed",
	"LoanLiquidated":              "loan_liquidated",
	"LoanSentToLiquidator":        "loan_sent_to_liquidator",
}

func parseGondiEvents(data []byte) map[common.Hash]abi.Event {
	parsed, err := abi.JSON(bytes.NewReader(data))
	if err != nil {
		panic(err)
	}
	result := make(map[common.Hash]abi.Event, len(parsed.Events))
	for _, event := range parsed.Events {
		result[event.ID] = event
	}
	return result
}

func (d *Decoder) decodeGondi(target contractTarget, lg types.Log, blockTime uint64) (store.Event, bool, error) {
	spec, ok := gondiEvents[target.contract.Kind][lg.Topics[0]]
	if !ok {
		return store.Event{}, false, nil
	}
	fields := map[string]any{}
	if len(lg.Topics) != 1 {
		return store.Event{}, true, fmt.Errorf("unexpected indexed fields in GONDI %s", spec.Name)
	}
	if err := spec.Inputs.UnpackIntoMap(fields, lg.Data); err != nil {
		return store.Event{}, true, fmt.Errorf("decode GONDI %s: %w", spec.Name, err)
	}

	event := baseEvent(target, lg, blockTime, target.contract.Kind, gondiEventTypes[spec.Name])
	payload := map[string]any{"eventName": spec.Name}
	for _, name := range []string{"loanId", "oldLoanId", "newLoanId", "renegotiationId", "fee", "totalFee", "totalRepayment"} {
		if value, ok := fields[name].(*big.Int); ok {
			payload[name] = value.String()
		}
	}
	if old, ok := fields["loanId"].(*big.Int); ok && spec.Name == "LoanRefinancedFromNewOffers" {
		payload["oldLoanId"] = old.String()
	}
	if foreclosed, ok := fields["foreclosed"].(bool); ok {
		payload["foreclosed"] = foreclosed
	}
	if liquidator, ok := fields["liquidator"].(common.Address); ok {
		payload["liquidator"] = lowerAddress(liquidator)
	}
	if value, ok := fields["loan"]; ok {
		// The ABI generates the tuple type; both versions share these named fields.
		loan := reflect.ValueOf(value)
		event.Actor = lowerAddress(loan.FieldByName("Borrower").Interface().(common.Address))
		principal := loan.FieldByName("PrincipalAmount").Interface().(*big.Int)
		currency := lowerAddress(loan.FieldByName("PrincipalAddress").Interface().(common.Address))
		payload["borrower"] = event.Actor
		payload["principalAsset"] = currency
		payload["principalAmount"] = principal.String()
		payload["collateralContract"] = lowerAddress(loan.FieldByName("NftCollateralAddress").Interface().(common.Address))
		payload["collateralTokenId"] = loan.FieldByName("NftCollateralTokenId").Interface().(*big.Int).String()
		tranches := loan.FieldByName("Tranche")
		lenders := make([]string, 0, tranches.Len())
		for j := 0; j < tranches.Len(); j++ {
			lender := lowerAddress(tranches.Index(j).FieldByName("Lender").Interface().(common.Address))
			lenders = append(lenders, lender)
		}
		payload["lenders"] = lenders
		if len(lenders) == 1 {
			event.Counterparty = lenders[0]
		}
		if private := loan.FieldByName("LenderRefinanceDisabled"); private.IsValid() {
			payload["lenderRefinanceDisabled"] = private.Bool()
		}
		event.AmountRaw = principal.String()
		event.AssetSymbol, _ = d.assetMeta(currency)
		if asset, known := d.assets[currency]; known {
			event.Amount = tokenAmount(principal, asset.Decimals)
		}
		// Refinancing is not new borrowing. Only originations contribute to principal volume.
		if spec.Name == "LoanEmitted" {
			event.ReferenceSymbol, event.ReferenceAmount = event.AssetSymbol, event.Amount
		}
	} else if repayment, ok := fields["totalRepayment"].(*big.Int); ok {
		// The repayment log gives no currency; retain the raw amount without assuming units.
		event.AmountRaw = repayment.String()
	}
	event.PayloadJSON = marshalPayload(payload)
	return event, true, nil
}

func lowerAddress(address common.Address) string { return strings.ToLower(address.Hex()) }
