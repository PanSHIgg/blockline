package store

type Block struct {
	Number     uint64
	Hash       string
	ParentHash string
	Timestamp  uint64
}

type RawLog struct {
	BlockNumber uint64
	BlockHash   string
	TxHash      string
	TxIndex     uint
	LogIndex    uint
	Address     string
	Topic0      string
	TopicsJSON  string
	Data        string
	Removed     bool
}

type Event struct {
	ProjectID       string  `json:"projectId"`
	ContractAddress string  `json:"contractAddress"`
	Protocol        string  `json:"protocol"`
	EventType       string  `json:"eventType"`
	BlockNumber     uint64  `json:"blockNumber"`
	BlockTime       uint64  `json:"blockTime"`
	TxHash          string  `json:"txHash"`
	LogIndex        uint    `json:"logIndex"`
	Actor           string  `json:"actor"`
	Counterparty    string  `json:"counterparty"`
	AssetSymbol     string  `json:"assetSymbol"`
	Amount          float64 `json:"amount"`
	AmountRaw       string  `json:"amountRaw"`
	Token0Symbol    string  `json:"token0Symbol"`
	Token0Amount    float64 `json:"token0Amount"`
	Token1Symbol    string  `json:"token1Symbol"`
	Token1Amount    float64 `json:"token1Amount"`
	ReferenceAmount float64 `json:"referenceAmount"`
	ReferenceSymbol string  `json:"referenceSymbol"`
	PayloadJSON     string  `json:"payloadJson"`
}

type Coverage struct {
	FirstIndexedTime uint64 `json:"firstIndexedTime"`
	LastIndexedBlock uint64 `json:"lastIndexedBlock"`
	LastIndexedTime  uint64 `json:"lastIndexedTime"`
}

type IndexerStatus struct {
	Coverage
	BlockCount  int64 `json:"blockCount"`
	RawLogCount int64 `json:"rawLogCount"`
	EventCount  int64 `json:"eventCount"`
}

type ProjectStats struct {
	ProjectID       string   `json:"projectId"`
	EventCount      int64    `json:"eventCount"`
	TxCount         int64    `json:"txCount"`
	Volume          float64  `json:"volume"`
	VolumeUnit      string   `json:"volumeUnit"`
	ActiveAddresses int64    `json:"activeAddresses"`
	LatestBlockTime uint64   `json:"latestBlockTime"`
	ReferenceUnits  []string `json:"referenceUnits"`
}

type TimeseriesPoint struct {
	Bucket string  `json:"bucket"`
	Value  float64 `json:"value"`
}

type BreakdownRow struct {
	Label           string  `json:"label"`
	EventCount      int64   `json:"eventCount"`
	Amount          float64 `json:"amount"`
	ReferenceAmount float64 `json:"referenceAmount"`
	ReferenceSymbol string  `json:"referenceSymbol"`
}

type TopAddressRow struct {
	Address         string  `json:"address"`
	EventCount      int64   `json:"eventCount"`
	ReferenceAmount float64 `json:"referenceAmount"`
	ReferenceSymbol string  `json:"referenceSymbol"`
}
