// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package registry

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ayode-institute/eland/internal/view/sassaby"
)

// HistoryStat is one past instance's measured cost and activity. Token counts
// come from the provider-attempt records in the raw gateway journal; tool calls
// from the run telemetry; start, end and wall from the leaf's session rows.
// Cost is absent when no session store recorded one: a zero would be a price
// the writers never observed.
type HistoryStat struct {
	Start           time.Time
	End             time.Time
	Running         bool
	Wall            time.Duration
	CostUSD         *float64
	CostEstimated   bool
	InputTokens     int64
	CachedTokens    int64
	OutputTokens    int64
	ReasoningTokens int64
	ToolCalls       int
}

// HistoryStat gathers one instance's metrics.
func (l *Leaf) HistoryStat(instance string) (HistoryStat, error) {
	spans, _, err := l.Sessions(0)
	if err != nil {
		return HistoryStat{}, err
	}
	for index := range spans {
		if spans[index].Instance == instance {
			return l.historyStat(spans[index]), nil
		}
	}
	return HistoryStat{}, fmt.Errorf("no instance %q in this leaf's session history", instance)
}

// historyStat gathers one session's metrics from its span.
func (l *Leaf) historyStat(span SessionSpan) HistoryStat {
	stat := HistoryStat{Running: !span.Stopped}
	if start := parseInstant(span.StartedAt); !start.IsZero() {
		stat.Start = start
	}
	if span.Stopped {
		if end := parseInstant(span.StoppedAt); !end.IsZero() {
			stat.End = end
		} else if !stat.Start.IsZero() && span.WallMs > 0 {
			stat.End = stat.Start.Add(time.Duration(span.WallMs) * time.Millisecond)
		}
		stat.Wall = time.Duration(span.WallMs) * time.Millisecond
	} else if !stat.Start.IsZero() {
		stat.Wall = time.Since(stat.Start)
	}
	usage := l.usageOf(span)
	stat.InputTokens, stat.CachedTokens, stat.OutputTokens, stat.ReasoningTokens =
		usage.input, usage.cached, usage.output, usage.reasoning
	stat.CostUSD = usage.cost
	stat.CostEstimated = usage.costEstimated
	if span.Storage != nil {
		stat.ToolCalls = toolCalls(telemetryDir(span.Storage.LogDir), span.Instance)
	}
	if cost := sessionCost(span.SessionID); cost != nil {
		stat.CostUSD = cost
	}
	return stat
}

// UsageStat is the measured use of every agent log recorded for a leaf, summed:
// every session that has worked the issue, across every step and every route.
// CostUSD is nil when any instance with measured usage has no cost of its own,
// because a partial total is not a total; CostEstimated marks a total where at
// least one instance's charge had to be priced from the catalog.
type UsageStat struct {
	InputTokens     int64
	CachedTokens    int64
	OutputTokens    int64
	ReasoningTokens int64
	ToolCalls       int
	// Agents is how many instances the leaf's history lists; Wall is their
	// elapsed time summed, with the running instance measured to WallAt.
	// Running says the newest instance contributed live elapsed time.
	Agents        int
	Wall          time.Duration
	WallAt        time.Time
	Running       bool
	CostUSD       *float64
	CostEstimated bool
}

// summaryUsage is one agent's completion summary: the cumulative totals the
// gateway writes to @summary at every turn boundary. It is the board's cheap
// source, so a row total does not parse the agent's raw journal.
type summaryUsage struct {
	Instance   string `json:"instance"`
	SrcSeq     int64  `json:"srcSeq"`
	TokenUsage *struct {
		Prompt     *int64 `json:"prompt"`
		Cached     *int64 `json:"cached"`
		Completion *int64 `json:"completion"`
		Reasoning  *int64 `json:"reasoning"`
	} `json:"tokenUsage"`
	CostUSD  *string `json:"costUSD"`
	Unpriced []struct {
		Provider   string `json:"provider"`
		Model      string `json:"model"`
		Prompt     int64  `json:"prompt"`
		Cached     int64  `json:"cached"`
		Completion int64  `json:"completion"`
	} `json:"unpriced"`
}

// completions returns the newest completion summary per instance. Summaries are
// per-turn running totals, so the last row is the instance's total.
func (l *Leaf) completions() (map[string]summaryUsage, error) {
	latest := map[string]summaryUsage{}
	rows, err := sassaby.All(filepath.Join(l.Path, "@summary"))
	if err != nil {
		if errors.Is(err, sassaby.ErrNoRecord) {
			return latest, nil
		}
		return nil, err
	}
	for _, row := range rows {
		var summary summaryUsage
		if json.Unmarshal(row.Bytes, &summary) != nil || summary.Instance == "" {
			continue
		}
		if prior, ok := latest[summary.Instance]; !ok || summary.SrcSeq >= prior.SrcSeq {
			latest[summary.Instance] = summary
		}
	}
	return latest, nil
}

// summaryUsageOf converts a completion summary into the same raw shape the
// journal reader produces, so pricing and the estimate marker follow one rule.
func summaryUsageOf(summary summaryUsage) rawUsage {
	usage := rawUsage{}
	if summary.TokenUsage != nil {
		if summary.TokenUsage.Prompt != nil {
			usage.input = *summary.TokenUsage.Prompt
		}
		if summary.TokenUsage.Cached != nil {
			usage.cached = *summary.TokenUsage.Cached
		}
		if summary.TokenUsage.Completion != nil {
			usage.output = *summary.TokenUsage.Completion
		}
		if summary.TokenUsage.Reasoning != nil {
			usage.reasoning = *summary.TokenUsage.Reasoning
		}
	}
	if summary.CostUSD != nil {
		if value, err := strconv.ParseFloat(*summary.CostUSD, 64); err == nil && value >= 0 {
			usage.recorded = &value
		}
	}
	for _, item := range summary.Unpriced {
		usage.unpriced = append(usage.unpriced, unpricedUsage{
			Provider: item.Provider, Model: item.Model,
			Input: item.Prompt, Cached: item.Cached, Output: item.Completion,
		})
	}
	return usage.priced()
}

// UsageStat sums the measured use of every agent log recorded for this leaf:
// every session that has worked the issue, including an earlier route. An
// instance's completion summary is authoritative when it exists; an older
// instance without one falls back to its raw journal.
func (l *Leaf) UsageStat() (UsageStat, error) {
	spans, _, err := l.Sessions(0)
	if err != nil {
		return UsageStat{}, err
	}
	completions, err := l.completions()
	if err != nil {
		return UsageStat{}, err
	}
	total := UsageStat{}
	tools := map[string]int{}
	dirs := map[string]bool{}
	for _, span := range spans {
		if span.Storage != nil {
			dirs[telemetryDir(span.Storage.LogDir)] = true
		}
	}
	for dir := range dirs {
		for instance, count := range toolCallsByInstance(dir) {
			tools[instance] += count
		}
	}
	complete := true
	total.Agents = len(spans)
	for index, span := range spans {
		if span.Stopped {
			total.Wall += time.Duration(span.WallMs) * time.Millisecond
		} else if index == 0 {
			// Sessions are newest first, so only the first non-stopped span is
			// the running instance; an older instance with no stop row has no
			// measured wall and must not grow forever.
			if start := parseInstant(span.StartedAt); !start.IsZero() {
				total.Wall += time.Since(start)
				total.Running = true
			}
		}
		usage := rawUsage{}
		if summary, ok := completions[span.Instance]; ok && summary.TokenUsage != nil {
			usage = summaryUsageOf(summary)
		} else {
			// An older completion row (or none yet): its tokens may be absent or
			// withheld by the registry's secret redactor, so measure the journal.
			usage = l.usageOf(span)
		}
		total.InputTokens += usage.input
		total.CachedTokens += usage.cached
		total.OutputTokens += usage.output
		total.ReasoningTokens += usage.reasoning
		total.ToolCalls += tools[span.Instance]
		if !total.addCharge(usage) {
			complete = false
		}
	}
	if !complete {
		total.CostUSD = nil
		total.CostEstimated = false
	}
	total.WallAt = time.Now()
	return total, nil
}

// addCharge folds one instance's charge into the total and reports whether the
// total is still complete. An instance that ran model calls but has no charge
// leaves the total unknown; an instance that has not measured any usage yet
// contributes nothing and must not hide the charges beside it. A charge priced
// from the catalog marks the whole total estimated.
func (t *UsageStat) addCharge(usage rawUsage) bool {
	if usage.cost != nil {
		if t.CostUSD == nil {
			zero := 0.0
			t.CostUSD = &zero
		}
		*t.CostUSD += *usage.cost
		t.CostEstimated = t.CostEstimated || usage.costEstimated
		return true
	}
	return usage.input+usage.cached+usage.output+usage.reasoning == 0
}

// usageOf reads one session's raw journal, if the session recorded storage.
func (l *Leaf) usageOf(span SessionSpan) rawUsage {
	if span.Storage == nil || strings.TrimSpace(span.Storage.RunDir) == "" {
		return rawUsage{}
	}
	// The session row's `run` names the gateway run; the raw instance directory
	// is named by the supervisor instance. Resolve it by the instance under the
	// step's raw tree rather than guessing from the gateway key.
	rawPattern := filepath.Join(span.Storage.RunDir, "steps", span.Step, "klipspringer", "raw", "*", "*", span.Instance)
	rawDirs, _ := filepath.Glob(rawPattern)
	if len(rawDirs) == 0 {
		return rawUsage{}
	}
	return cachedRawTokenUsage(rawDirs[0])
}

// rawUsageCache holds one raw journal's totals until a segment changes. A
// finished instance is parsed once no matter how often the board refreshes; a
// live instance is re-read only when it has written.
var rawUsageCache sync.Map

type cachedRawUsage struct {
	signature string
	usage     rawUsage
}

// journalSignature changes when a segment grows, is replaced or is added.
func journalSignature(dir string) string {
	files, _ := filepath.Glob(filepath.Join(dir, "journal", "*.jsonl"))
	sort.Strings(files)
	var signature strings.Builder
	for _, file := range files {
		info, err := os.Stat(file)
		if err != nil {
			continue
		}
		fmt.Fprintf(&signature, "%s/%d/%d;", filepath.Base(file), info.Size(), info.ModTime().UnixNano())
	}
	return signature.String()
}

// usageCacheRoot is where a finished journal's totals are kept between
// processes. It is a variable so a test can point it at a temporary directory.
var usageCacheRoot = defaultUsageCacheRoot()

func defaultUsageCacheRoot() string {
	base, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(base, "oribi", "usage")
}

// diskUsage is one raw journal's cached total, valid only for the exact segment
// signature it was measured from.
type diskUsage struct {
	Version   int             `json:"version"`
	Signature string          `json:"signature"`
	Input     int64           `json:"input"`
	Cached    int64           `json:"cached"`
	Output    int64           `json:"output"`
	Reasoning int64           `json:"reasoning"`
	Recorded  *float64        `json:"recorded,omitempty"`
	Unpriced  []unpricedUsage `json:"unpriced,omitempty"`
}

func diskUsagePath(dir string) (string, bool) {
	if usageCacheRoot == "" {
		return "", false
	}
	sum := sha256.Sum256([]byte(dir))
	return filepath.Join(usageCacheRoot, hex.EncodeToString(sum[:])+".json"), true
}

// loadRawUsage reads a cached total only when it was measured from this exact
// segment signature; anything else is a miss.
func loadRawUsage(dir, signature string) (rawUsage, bool) {
	path, ok := diskUsagePath(dir)
	if !ok {
		return rawUsage{}, false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return rawUsage{}, false
	}
	var cached diskUsage
	if json.Unmarshal(data, &cached) != nil || cached.Version != 1 || cached.Signature != signature {
		return rawUsage{}, false
	}
	return rawUsage{
		input: cached.Input, cached: cached.Cached, output: cached.Output, reasoning: cached.Reasoning,
		recorded: cached.Recorded, unpriced: cached.Unpriced,
	}, true
}

// storeRawUsage persists a measured total. A failed write is not an error: the
// cache only saves the next process a journal read.
func storeRawUsage(dir, signature string, usage rawUsage) {
	path, ok := diskUsagePath(dir)
	if !ok {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return
	}
	data, err := json.Marshal(diskUsage{
		Version: 1, Signature: signature,
		Input: usage.input, Cached: usage.cached, Output: usage.output, Reasoning: usage.reasoning,
		Recorded: usage.recorded, Unpriced: usage.unpriced,
	})
	if err != nil {
		return
	}
	file, err := os.CreateTemp(filepath.Dir(path), "usage-*.tmp")
	if err != nil {
		return
	}
	temp := file.Name()
	if _, err = file.Write(data); err != nil {
		file.Close()
		os.Remove(temp)
		return
	}
	if err = file.Close(); err != nil {
		os.Remove(temp)
		return
	}
	if os.Rename(temp, path) != nil {
		os.Remove(temp)
	}
}

// cachedRawTokenUsage is rawTokenUsage with the finished-journal cache: memory
// first, then disk, then the journal itself.
func cachedRawTokenUsage(dir string) rawUsage {
	signature := journalSignature(dir)
	if value, ok := rawUsageCache.Load(dir); ok {
		cached := value.(cachedRawUsage)
		if cached.signature == signature {
			return cached.usage.priced()
		}
	}
	if usage, ok := loadRawUsage(dir, signature); ok {
		rawUsageCache.Store(dir, cachedRawUsage{signature: signature, usage: usage})
		return usage.priced()
	}
	usage := rawTokenUsage(dir)
	rawUsageCache.Store(dir, cachedRawUsage{signature: signature, usage: usage})
	storeRawUsage(dir, signature, usage)
	return usage.priced()
}

// rawTokenUsage sums the measured usage on each provider attempt in the step's
// raw journal. Attempts are deduplicated by record id: a journal may report the
// same attempt's start and finish, and a retried call is a second attempt with
// its own cost and tokens.
type rawUsage struct {
	input, cached, output, reasoning int64
	// cost is the total after pricing, and costEstimated marks a total where at
	// least one attempt had to be priced from the catalog. recorded and unpriced
	// are what the journal measured: they survive the cache so a charge can be
	// priced when the provider page arrives, without re-reading the journal.
	cost          *float64
	costEstimated bool
	recorded      *float64
	unpriced      []unpricedUsage
}

// unpricedUsage is one provider/model's measured attempts with no recorded
// charge, merged so pricing a finished instance needs only its model totals.
type unpricedUsage struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
	Input    int64  `json:"input"`
	Cached   int64  `json:"cached"`
	Output   int64  `json:"output"`
}

// rawTokenUsage sums the measured usage on each provider attempt in the step's
// raw journal. Attempts are deduplicated by record id: a journal may report the
// same attempt's start and finish, and a retried call is a second attempt with
// its own cost and tokens. Cost is computed from the provider catalog only when
// every attempt names a provider and model whose price is available; a partial
// estimate is not reported as a total.
func rawTokenUsage(rawDir string) rawUsage {
	type attemptUsage struct {
		input, cached, output, reasoning int64
		provider, model                  string
		cost                             *float64
		known                            bool
	}
	files, _ := filepath.Glob(filepath.Join(rawDir, "journal", "*.jsonl"))
	sort.Strings(files)
	attempts := map[string]*attemptUsage{}
	for _, file := range files {
		handle, err := os.Open(file)
		if err != nil {
			continue
		}
		scanner := bufio.NewScanner(handle)
		scanner.Buffer(make([]byte, 64*1024), 4<<20)
		for scanner.Scan() {
			// Most journal lines are provider deltas, not lifecycle records. A
			// substring check skips them before the expensive object decode.
			if !bytes.Contains(scanner.Bytes(), []byte(`"kind":"provider-attempt"`)) {
				continue
			}
			var outer map[string]any
			if json.Unmarshal(scanner.Bytes(), &outer) != nil {
				continue
			}
			data, _ := outer["data"].(map[string]any)
			if line, ok := data["line"].(map[string]any); ok {
				data, _ = line["data"].(map[string]any)
			}
			if data == nil || data["kind"] != "provider-attempt" {
				continue
			}
			id, _ := data["recordId"].(string)
			if id == "" {
				id = fmt.Sprintf("%v", data["eventId"])
			}
			attempt, _ := data["providerAttempt"].(map[string]any)
			usage, _ := attempt["usage"].(map[string]any)
			row := attempts[id]
			if row == nil {
				row = &attemptUsage{}
				attempts[id] = row
			}
			if value, ok := measuredValue(usage, "input"); ok {
				row.input, row.known = value, true
			}
			if value, ok := measuredValue(usage, "cached"); ok {
				row.cached, row.known = value, true
			}
			if value, ok := measuredValue(usage, "output"); ok {
				row.output, row.known = value, true
			}
			if value, ok := measuredValue(usage, "reasoning"); ok {
				row.reasoning, row.known = value, true
			}
			if provider, ok := knownString(attempt, "provider"); ok {
				row.provider = provider
			}
			if model, ok := knownString(attempt, "model"); ok {
				row.model = model
			}
			// Blesbok carries the provider charge as canonical decimal text,
			// because its record schema encodes no float.
			if cost, ok := attempt["costUSD"].(string); ok {
				if value, err := strconv.ParseFloat(cost, 64); err == nil && value >= 0 {
					row.cost = &value
				}
			}
		}
		_ = handle.Close()
	}
	var total rawUsage
	recorded := 0.0
	hasRecorded := false
	unpriced := map[string]*unpricedUsage{}
	for _, row := range attempts {
		if !row.known {
			continue
		}
		total.input += row.input
		total.cached += row.cached
		total.output += row.output
		total.reasoning += row.reasoning
		if row.cost != nil {
			recorded += *row.cost
			hasRecorded = true
			continue
		}
		key := row.provider + "\x00" + row.model
		entry := unpriced[key]
		if entry == nil {
			entry = &unpricedUsage{Provider: row.provider, Model: row.model}
			unpriced[key] = entry
		}
		entry.Input += row.input
		entry.Cached += row.cached
		entry.Output += row.output
	}
	if hasRecorded {
		total.recorded = &recorded
	}
	keys := make([]string, 0, len(unpriced))
	for key := range unpriced {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		total.unpriced = append(total.unpriced, *unpriced[key])
	}
	return total
}

// priced fills the total charge, pricing the unpriced attempts from the
// provider catalog. A missing price leaves the cost unknown rather than zero.
func (u rawUsage) priced() rawUsage {
	if len(u.unpriced) == 0 {
		if u.recorded != nil {
			u.cost = u.recorded
		}
		return u
	}
	total := 0.0
	if u.recorded != nil {
		total = *u.recorded
	}
	for _, item := range u.unpriced {
		price, ok := catalogPrice(item.Provider, item.Model)
		if !ok {
			u.cost, u.costEstimated = nil, false
			return u
		}
		total += price.cost(item.Input, item.Cached, item.Output)
		u.costEstimated = true
	}
	u.cost = &total
	return u
}

// knownString reads a provider/model identity only when the writer marked it
// known.
func knownString(attempt map[string]any, name string) (string, bool) {
	field, _ := attempt[name].(map[string]any)
	if field == nil || field["state"] != "known" {
		return "", false
	}
	value, _ := field["value"].(string)
	return value, value != ""
}

// price is one model's per-token prices and display metadata from the provider
// catalog.
type price struct {
	input, cached, output, reasoning float64
	name                             string
	creator                          string
}

// CatalogModel is one model's published metadata and per-token prices from the
// provider catalog. A field the provider page did not supply is empty or zero.
type CatalogModel struct {
	Name          string
	Creator       string
	InputCost     float64
	CachedCost    float64
	OutputCost    float64
	ReasoningCost float64
}

// CatalogModelFor returns the cached catalog metadata and per-token prices for
// one provider/model, fetching that provider's page once when needed.
func CatalogModelFor(provider, model string) (CatalogModel, bool) {
	price, ok := catalogPrice(provider, model)
	if !ok {
		return CatalogModel{}, false
	}
	return CatalogModel{
		Name: price.name, Creator: price.creator,
		InputCost: price.input, CachedCost: price.cached, OutputCost: price.output,
		ReasoningCost: price.reasoning,
	}, true
}

func (p price) cost(input, cached, output int64) float64 {
	if cached > input {
		cached = input
	}
	return float64(input-cached)*p.input + float64(cached)*p.cached + float64(output)*p.output
}

// catalogPages holds one provider's published price page, fetched once. The
// first caller starts the fetch and waits at most catalogWait; every later
// caller reads the page or reports the price as unknown until it lands. A
// failed fetch is cached as an empty page so a blocked network is not retried on
// every refresh.
var catalogPages sync.Map

const catalogWait = 1500 * time.Millisecond

type catalogPage struct {
	prices map[string]price
}

type catalogFetch struct {
	done chan struct{}
	page catalogPage
}

func catalogPrice(provider, model string) (price, bool) {
	if provider == "" || model == "" {
		return price{}, false
	}
	endpoint, known := catalogEndpoint(provider)
	if !known {
		return price{}, false
	}
	value, loaded := catalogPages.Load(provider)
	if !loaded {
		fetch := &catalogFetch{done: make(chan struct{})}
		value, loaded = catalogPages.LoadOrStore(provider, fetch)
		if !loaded {
			go func() {
				fetch.page = fetchCatalog(endpoint)
				close(fetch.done)
			}()
			select {
			case <-fetch.done:
			case <-time.After(catalogWait):
				return price{}, false
			}
		}
	}
	fetch := value.(*catalogFetch)
	select {
	case <-fetch.done:
		result, ok := fetch.page.prices[model]
		return result, ok
	default:
		return price{}, false
	}
}

// catalogEndpoint names the public price page for a provider.
func catalogEndpoint(provider string) (string, bool) {
	switch provider {
	case "vercel":
		return "https://ai-gateway.vercel.sh/v1/models", true
	case "openrouter":
		return "https://openrouter.ai/api/v1/models", true
	}
	return "", false
}

// fetchCatalog reads one provider page into per-model prices. A page that cannot
// be read is empty, which reads as "no price" rather than as a zero charge.
func fetchCatalog(endpoint string) catalogPage {
	page := catalogPage{prices: map[string]price{}}
	client := &http.Client{Timeout: 6 * time.Second}
	response, err := client.Get(endpoint)
	if err != nil {
		return page
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return page
	}
	var body struct {
		Data []struct {
			ID      string         `json:"id"`
			Name    string         `json:"name"`
			OwnedBy string         `json:"owned_by"`
			Pricing map[string]any `json:"pricing"`
		} `json:"data"`
	}
	if json.NewDecoder(io.LimitReader(response.Body, 16<<20)).Decode(&body) != nil {
		return page
	}
	for _, entry := range body.Data {
		in := parsePrice(entry.Pricing, "input", "prompt")
		out := parsePrice(entry.Pricing, "output", "completion")
		if in == 0 && out == 0 {
			continue
		}
		cached := parsePrice(entry.Pricing, "input_cache_read")
		if cached == 0 {
			cached = in
		}
		reasoning := parsePrice(entry.Pricing, "internal_reasoning", "reasoning")
		name, creator := catalogNameAndCreator(entry.ID, entry.Name, entry.OwnedBy)
		page.prices[entry.ID] = price{input: in, cached: cached, output: out, reasoning: reasoning, name: name, creator: creator}
	}
	return page
}

// catalogNameAndCreator separates a catalog entry's display model name from its
// creator. OpenRouter names read "Creator: Model", while Vercel names the model
// and carries owned_by separately.
func catalogNameAndCreator(id, rawName, ownedBy string) (name, creator string) {
	name = strings.TrimSpace(rawName)
	creator = strings.TrimSpace(ownedBy)
	if index := strings.Index(name, ": "); index > 0 {
		if creator == "" {
			creator = strings.TrimSpace(name[:index])
		}
		name = strings.TrimSpace(name[index+2:])
	}
	if creator == "" {
		if slash := strings.Index(id, "/"); slash > 0 {
			creator = strings.TrimSpace(id[:slash])
		}
	}
	return name, creator
}

func parsePrice(fields map[string]any, names ...string) float64 {
	for _, name := range names {
		switch value := fields[name].(type) {
		case string:
			if parsed, err := strconv.ParseFloat(strings.TrimSpace(value), 64); err == nil {
				return parsed
			}
		case float64:
			return value
		}
	}
	return 0
}

// measuredValue reads one usage count only when the writer marked it known. An
// unreported count is not a zero.
func measuredValue(usage map[string]any, name string) (int64, bool) {
	field, _ := usage[name].(map[string]any)
	if field == nil || field["state"] != "known" {
		return 0, false
	}
	switch value := field["value"].(type) {
	case float64:
		return int64(value), true
	case json.Number:
		number, err := value.Int64()
		return number, err == nil
	}
	return 0, false
}

// toolCalls counts the distinct tool calls the run telemetry attributes to one
// instance. The phase rows pair start/end by callId.
func toolCalls(dir, instance string) int {
	return toolCallsByInstance(dir)[instance]
}

// toolCallsByInstance counts every instance's distinct tool calls in one pass:
// the telemetry file is shared by the run, so counting one instance at a time
// would read it once per instance.
func toolCallsByInstance(dir string) map[string]int {
	file, err := os.Open(filepath.Join(dir, "tools.jsonl"))
	if err != nil {
		return map[string]int{}
	}
	defer file.Close()
	calls := map[string]map[string]bool{}
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 64*1024), 4<<20)
	for scanner.Scan() {
		var row struct {
			Instance string `json:"instance"`
			CallID   string `json:"callId"`
		}
		if json.Unmarshal(scanner.Bytes(), &row) != nil || row.Instance == "" || row.CallID == "" {
			continue
		}
		if calls[row.Instance] == nil {
			calls[row.Instance] = map[string]bool{}
		}
		calls[row.Instance][row.CallID] = true
	}
	counts := map[string]int{}
	for instance, ids := range calls {
		counts[instance] = len(ids)
	}
	return counts
}

// sessionCost reads the OpenCode session store's cost when the session id is
// present. The store is external to the registry and may be absent or rotated;
// an absent cost stays absent rather than becoming a zero.
func sessionCost(sessionID string) *float64 {
	if strings.TrimSpace(sessionID) == "" {
		return nil
	}
	// Filled by the command layer, which owns the external store. The registry
	// deliberately does not shell out to a database from a read.
	return nil
}
