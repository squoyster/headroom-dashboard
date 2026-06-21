package headroom

// ponytail: types model only fields the dashboard reads. Unknown JSON fields
// are ignored by encoding/json, so anything not rendered here is dropped to
// keep the model honest about what the UI actually consumes.

// Stats is the decoded /stats payload.
type Stats struct {
	Summary   Summary        `json:"summary"`
	Requests  Requests       `json:"requests"`
	Tokens    Tokens         `json:"tokens"`
	Latency   Latency        `json:"latency"`
	Overhead  Latency        `json:"overhead"`
	TTFB      Latency        `json:"ttfb"`
	Cost      Cost           `json:"cost"`
	Prefix    PrefixCache    `json:"prefix_cache"`
	ProxyIn   ProxyInbound   `json:"proxy_inbound"`
	MCP       MCP            `json:"mcp"`
	CompCache CompressionCache `json:"compression_cache"`
	Context   ContextTool    `json:"context_tool"`
	Recent    []RecentRequest `json:"recent_requests"`
}

// Summary holds the headline proxy summary.
type Summary struct {
	Mode         string             `json:"mode"`
	PrimaryModel string             `json:"primary_model"`
	Compression  SummaryCompression `json:"compression"`
	Cost         SummaryCost        `json:"cost"`
}

type SummaryCompression struct {
	RequestsCompressed int64   `json:"requests_compressed"`
	AvgCompressionPct  float64 `json:"avg_compression_pct"`
	BestCompressionPct float64 `json:"best_compression_pct"`
	BestDetail         string  `json:"best_detail"`
	TotalTokensRemoved int64   `json:"total_tokens_removed"`
}

type SummaryCost struct {
	WithoutHeadroomUSD    float64 `json:"without_headroom_usd"`
	WithHeadroomUSD       float64 `json:"with_headroom_usd"`
	TotalSavedUSD         float64 `json:"total_saved_usd"`
	CacheSavingsUSD       float64 `json:"cache_savings_usd"`
	CompressionSavingsUSD float64 `json:"compression_savings_usd"`
}

// Requests summarises request counts split by provider/model/stack.
type Requests struct {
	Total       int64            `json:"total"`
	Cached      int64            `json:"cached"`
	RateLimited int64            `json:"rate_limited"`
	Failed      int64            `json:"failed"`
	ByProvider  map[string]int64 `json:"by_provider"`
	ByModel     map[string]int64 `json:"by_model"`
	ByStack     map[string]int64 `json:"by_stack"`
}

// Tokens aggregates token counts across the proxy.
type Tokens struct {
	Input                   int64   `json:"input"`
	Output                  int64   `json:"output"`
	Saved                   int64   `json:"saved"`
	ProxyCompressionSaved   int64   `json:"proxy_compression_saved"`
	CLIFilteringSaved       int64   `json:"cli_filtering_saved"`
	RTKSaved                int64   `json:"rtk_saved"`
	LeanCtxSaved            int64   `json:"lean_ctx_saved"`
	TotalBefore             int64   `json:"total_before_compression"`
	AllLayersSaved          int64   `json:"all_layers_saved"`
	SavingsPercent          float64 `json:"savings_percent"`
	AllLayersSavingsPercent float64 `json:"all_layers_savings_percent"`
}

// Latency is a reusable min/avg/max triad (ms).
type Latency struct {
	AverageMS     float64 `json:"average_ms"`
	MinMS         float64 `json:"min_ms"`
	MaxMS         float64 `json:"max_ms"`
	TotalRequests int64   `json:"total_requests"`
}

// Cost tracks dollar savings attribution (top-level /stats cost node).
type Cost struct {
	TotalInputCostUSD float64 `json:"total_input_cost_usd"`
	SavingsUSD        float64 `json:"savings_usd"`
}

// PrefixCache describes provider prefix-cache behaviour.
type PrefixCache struct {
	Totals PrefixTotals `json:"totals"`
	Freeze PrefixFreeze `json:"prefix_freeze"`
}

type PrefixTotals struct {
	CacheReadTokens    int64   `json:"cache_read_tokens"`
	CacheWrite5MTokens int64   `json:"cache_write_5m_tokens"`
	CacheWrite1HTokens int64   `json:"cache_write_1h_tokens"`
	CacheWrite5MReqs   int64   `json:"cache_write_5m_requests"`
	CacheWrite1HReqs   int64   `json:"cache_write_1h_requests"`
	Requests           int64   `json:"requests"`
	HitRequests        int64   `json:"hit_requests"`
	BustCount          int64   `json:"bust_count"`
	BustWriteTokens    int64   `json:"bust_write_tokens"`
	NetSavingsUSD      float64 `json:"net_savings_usd"`
	RequestHitRate     float64 `json:"request_hit_rate"`
}

type PrefixFreeze struct {
	BustsAvoided    int64 `json:"busts_avoided"`
	TokensPreserved int64 `json:"tokens_preserved"`
}

// HealthCheck is shared by /health and /readyz.
type HealthCheck struct {
	Enabled bool   `json:"enabled"`
	Ready   bool   `json:"ready"`
	Status  string `json:"status"`
	Error   string `json:"error"`
}

// ProxyInbound is the proxy's own inbound HTTP accounting.
type ProxyInbound struct {
	Active int64 `json:"active"`
}

// MCP summarises the memory/compression tool.
type MCP struct {
	Compressions int64 `json:"compressions"`
	Retrievals   int64 `json:"retrievals"`
}

// CompressionCache describes the CCR (compressed-context) cache.
type CompressionCache struct {
	Mode                   string `json:"mode"`
	CCREntries             int64  `json:"ccr_entries"`
	CCRMaxEntries          int64  `json:"ccr_max_entries"`
	CompressedTokensCached int64  `json:"compressed_tokens_cached"`
	CCRRetrievals          int64  `json:"ccr_retrievals"`
}

// ContextTool describes the CLI context tool (RTK/LeanCtx) state.
type ContextTool struct {
	Tool      string `json:"tool"`
	Label     string `json:"label"`
	Available bool   `json:"available"`
}

// RecentRequest is a single recent request entry.
type RecentRequest struct {
	Time      string  `json:"time"`
	Method    string  `json:"method"`
	Status    int     `json:"status"`
	Model     string  `json:"model"`
	Provider  string  `json:"provider"`
	TokensIn  int64   `json:"tokens_in"`
	TokensOut int64   `json:"tokens_out"`
	Saved     int64   `json:"saved"`
	Latency   float64 `json:"latency_ms"`
}

// ---------------------------------------------------------------------------
// /health
// ---------------------------------------------------------------------------

// Health is the decoded /health (also /readyz) payload.
type Health struct {
	Service   string                 `json:"service"`
	Status    string                 `json:"status"`
	Ready     bool                   `json:"ready"`
	Version   string                 `json:"version"`
	UptimeSec float64                `json:"uptime_seconds"`
	Checks    map[string]HealthCheck `json:"checks"`
	Runtime   HealthRuntime          `json:"runtime"`
	RustCore  string                 `json:"rust_core"`
	Config    HealthConfig           `json:"config"`
}

type HealthRuntime struct {
	AnthropicPreUpstream PreUpstream     `json:"anthropic_pre_upstream"`
	CompressionExecutor  CompressionExec `json:"compression_executor"`
	WebSocketSessions    WSSessions      `json:"websocket_sessions"`
}

type PreUpstream struct {
	ResolvedConcurrency int    `json:"resolved_concurrency"`
	Source              string `json:"source"`
}

type CompressionExec struct {
	MaxWorkers int `json:"max_workers"`
	Queued     int `json:"queued"`
	Running    int `json:"running"`
}

type WSSessions struct {
	ActiveSessions   int `json:"active_sessions"`
	ActiveRelayTasks int `json:"active_relay_tasks"`
}

type HealthConfig struct {
	Backend            string   `json:"backend"`
	Optimize           bool     `json:"optimize"`
	Cache              bool     `json:"cache"`
	RateLimit          bool     `json:"rate_limit"`
	Memory             bool     `json:"memory"`
	Learn              bool     `json:"learn"`
	CodeGraph          bool     `json:"code_graph"`
	MinTokensToCrush   int      `json:"min_tokens_to_crush"`
	MaxItemsAfterCrush int      `json:"max_items_after_crush"`
	TargetSavingsPct   *float64 `json:"target_savings_percent"`
}

// ---------------------------------------------------------------------------
// /stats-history
// ---------------------------------------------------------------------------

// History is the decoded /stats-history payload.
type History struct {
	Lifetime       HistoryBucket  `json:"lifetime"`
	DisplaySession HistoryBucket  `json:"display_session"`
	RecentHistory  []HistoryPoint `json:"recent_history"`
}

type HistoryBucket struct {
	Requests              int64   `json:"requests"`
	TokensSaved           int64   `json:"tokens_saved"`
	CompressionSavingsUSD float64 `json:"compression_savings_usd"`
	TotalInputTokens      int64   `json:"total_input_tokens"`
	TotalInputCostUSD     float64 `json:"total_input_cost_usd"`
	SavingsPct            float64 `json:"savings_pct"`
	LastActivityAt        *string `json:"last_activity_at"`
}

type HistoryPoint struct {
	TokensSaved int64   `json:"tokens_saved"`
	SavingsUSD  float64 `json:"savings_usd"`
	SavingsPct  float64 `json:"savings_pct"`
}
