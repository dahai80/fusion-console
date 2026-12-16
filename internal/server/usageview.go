package server

// usageview.go aggregates raw fusion-harness usage rows (usage.query over
// UDS, v1.6 spec 5.4) into the dashboard shapes the web frontend already
// consumes. The console owns presentation aggregation only — the ledger and
// its accounting stay with the shared harness service. Reads degrade to an
// offline envelope upstream of this file; nothing here degrades silently.

import (
	"sort"
	"strings"
	"time"

	"github.com/dahai80/fusion-console/internal/harness"
)

// usageTZ builds the viewer's zone from a UTC offset in minutes (JS
// -new Date().getTimezoneOffset()).
func usageTZ(offsetMin int) *time.Location {
	return time.FixedZone("viewer", offsetMin*60)
}

// usageDay renders a row timestamp as the viewer's YYYY-MM-DD.
func usageDay(ts int64, loc *time.Location) string {
	return time.Unix(ts, 0).In(loc).Format("2006-01-02")
}

// usageRole classifies a ledger source: "agent:<name>" is dispatched worker
// spend, everything else is brain (chat) spend.
func usageRole(source string) string {
	if strings.HasPrefix(source, "agent:") {
		return "worker"
	}
	return "brain"
}

// rangeSince returns the cutoff unix time for a dashboard range id.
func rangeSince(rangeID string, now time.Time) int64 {
	switch rangeID {
	case "today":
		return now.AddDate(0, 0, -1).Unix()
	case "month":
		return now.AddDate(0, -1, 0).Unix()
	case "all":
		return 0
	default: // week
		return now.AddDate(0, 0, -7).Unix()
	}
}

type usageAgg struct {
	records   int64
	measured  int64
	tokensIn  int64
	tokensOut int64
	costUSD   float64
}

func (a *usageAgg) add(r harness.UsageRow) {
	a.records++
	if r.Measured {
		a.measured++
	}
	a.tokensIn += r.TokensIn
	a.tokensOut += r.TokensOut
	a.costUSD += r.CostUSD
}

func (a *usageAgg) tokens() int64 { return a.tokensIn + a.tokensOut }

// usageDashboardView builds the /api/dashboard payload: brain-vs-worker
// buckets, per-day series, participants, and totals for the requested range.
func usageDashboardView(rows []harness.UsageRow, tzMin int, rangeID string, workers []string) map[string]any {
	loc := usageTZ(tzMin)
	now := time.Now()
	since := rangeSince(rangeID, now)
	workerSet := map[string]bool{}
	for _, w := range workers {
		workerSet["agent:"+w] = true
	}

	totals := &usageAgg{}
	brain := &usageAgg{}
	worker := &usageAgg{}
	daily := map[string]*usageAgg{}
	participants := map[string]*usageAgg{}

	for _, r := range rows {
		if r.TS < since {
			continue
		}
		totals.add(r)
		day := usageDay(r.TS, loc)
		da := daily[day]
		if da == nil {
			da = &usageAgg{}
			daily[day] = da
		}
		da.add(r)
		pa := participants[r.Source]
		if pa == nil {
			pa = &usageAgg{}
			participants[r.Source] = pa
		}
		pa.add(r)
		if workerSet[r.Source] || usageRole(r.Source) == "worker" {
			worker.add(r)
		} else {
			brain.add(r)
		}
	}

	days := make([]string, 0, len(daily))
	for d := range daily {
		days = append(days, d)
	}
	sort.Strings(days)
	dailyOut := make([]map[string]any, 0, len(days))
	for _, d := range days {
		dailyOut = append(dailyOut, map[string]any{"day": d, "tokens": daily[d].tokens(), "measured": daily[d].measured})
	}
	buckets := append([]string(nil), days...)

	partOut := make([]map[string]any, 0, len(participants))
	for name, pa := range participants {
		role := usageRole(name)
		partOut = append(partOut, map[string]any{
			"role": role, "name": strings.TrimPrefix(name, "agent:"),
			"records": pa.records, "measured": pa.measured,
			"tokens_in": pa.tokensIn, "tokens_out": pa.tokensOut,
		})
	}
	sort.Slice(partOut, func(i, j int) bool {
		ni, nj := partOut[i]["name"].(string), partOut[j]["name"].(string)
		if partOut[i]["role"] != partOut[j]["role"] {
			return partOut[i]["role"] == "brain"
		}
		return ni < nj
	})

	return map[string]any{
		"source":       "harness",
		"start":        time.Unix(since, 0).UTC().Format("2006-01-02"),
		"end":          now.In(loc).Format("2006-01-02"),
		"range":        rangeID,
		"daily":        dailyOut,
		"bucket_unit":  "day",
		"buckets":      buckets,
		"participants": partOut,
		"totals": map[string]any{
			"records": totals.records, "measured": totals.measured,
			"brain_tokens": brain.tokens(), "worker_tokens": worker.tokens(),
			"brain_cost_usd": round4(brain.costUSD), "worker_cost_usd": round4(worker.costUSD),
		},
	}
}

// usageSeriesView builds the /api/dashboard/series payload: a year of
// per-day, per-participant token totals plus today/yesterday hourly curves.
func usageSeriesView(rows []harness.UsageRow, tzMin int) map[string]any {
	loc := usageTZ(tzMin)
	now := time.Now()
	today := now.In(loc).Format("2006-01-02")
	yesterday := now.AddDate(0, 0, -1).In(loc).Format("2006-01-02")

	// Participants in stable name order; values[] indexes into them.
	names := map[string]bool{}
	for _, r := range rows {
		names[r.Source] = true
	}
	ordered := make([]string, 0, len(names))
	for n := range names {
		ordered = append(ordered, n)
	}
	sort.Strings(ordered)
	idx := map[string]int{}
	for i, n := range ordered {
		idx[n] = i
	}

	type dayAgg struct {
		total    int64
		records  int64
		measured int64
		values   []int64
	}
	days := map[string]*dayAgg{}
	for _, r := range rows {
		d := usageDay(r.TS, loc)
		da := days[d]
		if da == nil {
			da = &dayAgg{values: make([]int64, len(ordered))}
			days[d] = da
		}
		da.total += r.TokensIn + r.TokensOut
		da.records++
		if r.Measured {
			da.measured++
		}
		da.values[idx[r.Source]] += r.TokensIn + r.TokensOut
	}

	seriesTotals := make([]int64, len(ordered))
	for _, da := range days {
		for i, v := range da.values {
			seriesTotals[i] += v
		}
	}
	seriesOut := make([]map[string]any, 0, len(ordered))
	for i, n := range ordered {
		seriesOut = append(seriesOut, map[string]any{"name": strings.TrimPrefix(n, "agent:"), "role": usageRole(n), "total": seriesTotals[i]})
	}

	dayKeys := make([]string, 0, len(days))
	for d := range days {
		dayKeys = append(dayKeys, d)
	}
	sort.Strings(dayKeys)
	daysOut := make([]map[string]any, 0, len(dayKeys))
	for _, d := range dayKeys {
		da := days[d]
		daysOut = append(daysOut, map[string]any{"day": d, "total": da.total, "records": da.records, "measured": da.measured, "values": da.values})
	}

	firstDay := today
	if len(dayKeys) > 0 {
		firstDay = dayKeys[0]
	}

	// Hourly curves for today and yesterday in the viewer's zone.
	hoursToday := make([]int64, 24)
	hoursYesterday := make([]int64, 24)
	for _, r := range rows {
		t := time.Unix(r.TS, 0).In(loc)
		switch t.Format("2006-01-02") {
		case today:
			hoursToday[t.Hour()] += r.TokensIn + r.TokensOut
		case yesterday:
			hoursYesterday[t.Hour()] += r.TokensIn + r.TokensOut
		}
	}

	return map[string]any{
		"source":        "harness",
		"tz_offset_min": tzMin,
		"today":         today,
		"start":         today,
		"first_day":     firstDay,
		"series":        seriesOut,
		"days":          daysOut,
		"hours":         map[string]any{"today": hoursToday, "yesterday": hoursYesterday},
	}
}

// usageCostReport builds the /api/costs payload: per-day per-source rows.
func usageCostReport(rows []harness.UsageRow, tzMin int) []map[string]any {
	loc := usageTZ(tzMin)
	type key struct {
		day, source string
	}
	agg := map[key]*usageAgg{}
	for _, r := range rows {
		k := key{usageDay(r.TS, loc), r.Source}
		a := agg[k]
		if a == nil {
			a = &usageAgg{}
			agg[k] = a
		}
		a.add(r)
	}
	keys := make([]key, 0, len(agg))
	for k := range agg {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].day != keys[j].day {
			return keys[i].day > keys[j].day // newest day first, matching the legacy report
		}
		return keys[i].source < keys[j].source
	})
	out := make([]map[string]any, 0, len(keys))
	for _, k := range keys {
		a := agg[k]
		out = append(out, map[string]any{
			"day": k.day, "source": k.source, "calls": a.records,
			"cost_usd": round4(a.costUSD), "tokens_in": a.tokensIn, "tokens_out": a.tokensOut,
		})
	}
	return out
}

// usageWorkerSpend builds the WorkerSpend map behind the Workers tab:
// "agent:<name>" -> lifetime calls/cost/tokens/last_run.
func usageWorkerSpend(rows []harness.UsageRow) map[string]map[string]any {
	out := map[string]map[string]any{}
	for _, r := range rows {
		if !strings.HasPrefix(r.Source, "agent:") {
			continue
		}
		m := out[r.Source]
		if m == nil {
			m = map[string]any{"calls": int64(0), "cost_usd": 0.0, "tokens_in": int64(0), "tokens_out": int64(0), "last_run": ""}
			out[r.Source] = m
		}
		m["calls"] = m["calls"].(int64) + 1
		m["cost_usd"] = m["cost_usd"].(float64) + r.CostUSD
		m["tokens_in"] = m["tokens_in"].(int64) + r.TokensIn
		m["tokens_out"] = m["tokens_out"].(int64) + r.TokensOut
		day := usageDay(r.TS, time.Local)
		if day > m["last_run"].(string) {
			m["last_run"] = day
		}
	}
	for _, m := range out {
		m["cost_usd"] = round4(m["cost_usd"].(float64))
	}
	return out
}

func round4(v float64) float64 {
	return float64(int64(v*10000+0.5)) / 10000
}
