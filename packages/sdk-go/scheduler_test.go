package spiderproxy

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"testing"
)

type stringList []string

func (s *stringList) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) > 0 && trimmed[0] == '"' {
		var single string
		if err := json.Unmarshal(trimmed, &single); err != nil {
			return err
		}
		*s = []string{single}
		return nil
	}
	var list []string
	if err := json.Unmarshal(trimmed, &list); err != nil {
		return err
	}
	*s = list
	return nil
}

type schedulerHealthStep struct {
	Op            string    `json:"op"`
	LatencyMs     float64   `json:"latencyMs"`
	Now           int64     `json:"now"`
	ExpectedState NodeState `json:"expectedState"`
}

type schedulerFinalMetrics struct {
	Requests             int       `json:"requests"`
	Successes            int       `json:"successes"`
	Failures             int       `json:"failures"`
	ConsecutiveFailures  int       `json:"consecutiveFailures"`
	ConsecutiveSuccesses int       `json:"consecutiveSuccesses"`
	State                NodeState `json:"state"`
	LatencyEwmaMs        float64   `json:"latencyEwmaMs"`
	SuccessRate          float64   `json:"successRate"`
}

type schedulerVector struct {
	ID               string             `json:"id"`
	Kind             string             `json:"kind"`
	Strategy         Strategy           `json:"strategy"`
	Nodes            []NodeInit         `json:"nodes"`
	Expected         stringList         `json:"expected"`
	ExpectedEligible []string           `json:"expectedEligible"`
	ExpectedProb     map[string]float64 `json:"expectedProbabilities"`
	RNGValues        []float64          `json:"rngValues"`
	SessionKey       string             `json:"sessionKey"`
	Domain           string             `json:"domain"`
	PolicyVersion    int                `json:"policyVersion"`
	ExpectedBucket   *int               `json:"expectedBucket"`
	Policies         []Policy           `json:"policies"`
	Cases            []struct {
		Hostname string  `json:"hostname"`
		Expected *string `json:"expected"`
	} `json:"cases"`
	Config              json.RawMessage        `json:"config"`
	Steps               []schedulerHealthStep  `json:"steps"`
	FinalMetrics        *schedulerFinalMetrics `json:"finalMetrics"`
	ExpectedScores      map[string]float64     `json:"expectedScores"`
	ExpectedAuto        string                 `json:"expectedAuto"`
	ExpectedLowest      string                 `json:"expectedLowestLatency"`
	ExpectedHighestRate string                 `json:"expectedHighestSuccessRate"`
	MinSamples          *int                   `json:"minSamples"`
	RequestCases        []struct {
		Region           *string  `json:"region"`
		PreferredRegions []string `json:"preferredRegions"`
		Expected         []string `json:"expected"`
	} `json:"requestCases"`
}

func loadSchedulerVectors(t *testing.T) []schedulerVector {
	t.Helper()
	var file struct {
		Version int               `json:"version"`
		Cases   []schedulerVector `json:"cases"`
	}
	readJSONFile(t, repoPath(t, "packages", "protocol", "test-vectors", "scheduler.json"), &file)
	if file.Version != 1 || len(file.Cases) != 11 {
		t.Fatalf("unexpected scheduler vector file: version=%d cases=%d", file.Version, len(file.Cases))
	}
	return file.Cases
}

func findSchedulerVector(t *testing.T, cases []schedulerVector, id string) schedulerVector {
	t.Helper()
	for _, vector := range cases {
		if vector.ID == id {
			return vector
		}
	}
	t.Fatalf("missing scheduler vector %s", id)
	return schedulerVector{}
}

func schedulerConfigFromVector(t *testing.T, raw json.RawMessage, minSamples *int) SchedulerConfig {
	t.Helper()
	cfg := DefaultSchedulerConfig()
	if len(raw) > 0 && string(bytes.TrimSpace(raw)) != "null" {
		if err := json.Unmarshal(raw, &cfg); err != nil {
			t.Fatalf("unmarshal scheduler config: %v", err)
		}
	}
	if minSamples != nil {
		cfg.MinSamples = *minSamples
	}
	return cfg
}

func nodeIDs(nodes []*NodeRuntime) []string {
	out := make([]string, 0, len(nodes))
	for _, node := range nodes {
		out = append(out, node.ID)
	}
	return out
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func schedulerFromVector(t *testing.T, vector schedulerVector, rng func() float64) *Scheduler {
	t.Helper()
	cfg := schedulerConfigFromVector(t, vector.Config, vector.MinSamples)
	return NewScheduler(SchedulerOptions{
		Nodes:  vector.Nodes,
		Config: &cfg,
		RNG:    rng,
		Clock:  func() int64 { return 1000 },
	})
}

func TestSchedulerSharedVectors(t *testing.T) {
	cases := loadSchedulerVectors(t)
	now := func() *int64 { v := int64(1000); return &v }

	t.Run("scheduler-001-round-robin", func(t *testing.T) {
		vector := findSchedulerVector(t, cases, "scheduler-001")
		scheduler := schedulerFromVector(t, vector, nil)
		picked := make([]string, 0, len(vector.Expected))
		for range vector.Expected {
			node, err := scheduler.Select(SelectOptions{Strategy: vector.Strategy, Now: now()})
			if err != nil {
				t.Fatalf("select: %v", err)
			}
			picked = append(picked, node.ID)
		}
		if !equalStrings(picked, vector.Expected) {
			t.Fatalf("round_robin sequence = %v, want %v", picked, vector.Expected)
		}
		if scheduler.Cursor() != len(vector.Expected) {
			t.Fatalf("cursor = %d, want %d", scheduler.Cursor(), len(vector.Expected))
		}
	})

	t.Run("scheduler-002-eligible", func(t *testing.T) {
		vector := findSchedulerVector(t, cases, "scheduler-002")
		scheduler := schedulerFromVector(t, vector, nil)
		if got := nodeIDs(scheduler.Eligible(EligibilityOptions{})); !equalStrings(got, vector.ExpectedEligible) {
			t.Fatalf("eligible = %v, want %v", got, vector.ExpectedEligible)
		}
	})

	t.Run("scheduler-003-weighted-random-probabilities", func(t *testing.T) {
		vector := findSchedulerVector(t, cases, "scheduler-003")
		weightOf := func(node NodeInit) float64 {
			if node.Weight != nil {
				return *node.Weight
			}
			return 100
		}
		total := 0.0
		for _, node := range vector.Nodes {
			total += weightOf(node)
		}
		for _, node := range vector.Nodes {
			if math.Abs(weightOf(node)/total-lookUpProb(vector, node.ID)) > 1e-12 {
				t.Fatalf("probability mismatch for %s", node.ID)
			}
			if math.Abs(weightOf(node)/total-vector.ExpectedProb[node.ID]) > 1e-12 {
				t.Fatalf("expected probability mismatch for %s", node.ID)
			}
		}
		lowRng := 0.249
		schedulerLow := schedulerFromVector(t, vector, func() float64 { return lowRng })
		node, err := schedulerLow.Select(SelectOptions{Strategy: vector.Strategy, Now: now()})
		if err != nil || node.ID != "a" {
			t.Fatalf("rng 0.249 selected %v (err %v), want a", node, err)
		}
		highRng := 0.25
		schedulerHigh := schedulerFromVector(t, vector, func() float64 { return highRng })
		node, err = schedulerHigh.Select(SelectOptions{Strategy: vector.Strategy, Now: now()})
		if err != nil || node.ID != "b" {
			t.Fatalf("rng 0.25 selected %v (err %v), want b", node, err)
		}
	})

	t.Run("scheduler-004-selection-rng-values", func(t *testing.T) {
		vector := findSchedulerVector(t, cases, "scheduler-004")
		index := 0
		scheduler := schedulerFromVector(t, vector, func() float64 {
			value := vector.RNGValues[index%len(vector.RNGValues)]
			index++
			return value
		})
		picked := make([]string, 0, len(vector.RNGValues))
		for range vector.RNGValues {
			node, err := scheduler.Select(SelectOptions{Strategy: vector.Strategy, Now: now()})
			if err != nil {
				t.Fatalf("select: %v", err)
			}
			picked = append(picked, node.ID)
		}
		if !equalStrings(picked, vector.Expected) {
			t.Fatalf("weighted_random picks = %v, want %v", picked, vector.Expected)
		}
	})

	for _, id := range []string{"scheduler-005", "scheduler-006"} {
		t.Run(id+"-affinity", func(t *testing.T) {
			vector := findSchedulerVector(t, cases, id)
			scheduler := schedulerFromVector(t, vector, nil)
			eligible := scheduler.Eligible(EligibilityOptions{})
			bucket := AffinityBucket(vector.SessionKey, vector.Domain, vector.PolicyVersion, len(eligible))
			if vector.ExpectedBucket != nil && bucket != *vector.ExpectedBucket {
				t.Fatalf("bucket = %d, want %d", bucket, *vector.ExpectedBucket)
			}
			node, err := scheduler.Select(SelectOptions{
				Strategy:      vector.Strategy,
				SessionKey:    vector.SessionKey,
				Hostname:      vector.Domain,
				PolicyVersion: vector.PolicyVersion,
				Affinity:      true,
				Now:           now(),
			})
			if err != nil {
				t.Fatalf("select: %v", err)
			}
			if len(vector.Expected) != 1 || node.ID != vector.Expected[0] {
				t.Fatalf("affinity pick = %s, want %v", node.ID, vector.Expected)
			}
		})
	}

	t.Run("scheduler-007-policy-match", func(t *testing.T) {
		vector := findSchedulerVector(t, cases, "scheduler-007")
		for _, entry := range vector.Cases {
			matched := MatchPolicy(vector.Policies, entry.Hostname)
			var got *string
			if matched != nil {
				domain := matched.Domain
				got = &domain
			}
			if entry.Expected == nil {
				if got != nil {
					t.Fatalf("%s matched %q, want nil", entry.Hostname, *got)
				}
				continue
			}
			if got == nil || *got != *entry.Expected {
				t.Fatalf("%s matched %v, want %q", entry.Hostname, got, *entry.Expected)
			}
		}
	})

	t.Run("scheduler-008-health", func(t *testing.T) {
		vector := findSchedulerVector(t, cases, "scheduler-008")
		cfg := schedulerConfigFromVector(t, vector.Config, vector.MinSamples)
		scheduler := NewScheduler(SchedulerOptions{
			Nodes:  []NodeInit{{ID: "n", Enabled: boolPtr(true)}},
			Config: &cfg,
		})
		node := scheduler.Node("n")
		if node == nil {
			t.Fatal("node n missing")
		}
		for i, step := range vector.Steps {
			switch step.Op {
			case "success":
				node.RecordSuccess(step.LatencyMs, step.Now)
			case "failure":
				node.RecordFailure(step.Now)
			case "refresh":
				node.Refresh(step.Now)
			default:
				t.Fatalf("step %d: unknown op %q", i, step.Op)
			}
			if node.State != step.ExpectedState {
				t.Fatalf("step %d (%s at %d): state = %s, want %s", i, step.Op, step.Now, node.State, step.ExpectedState)
			}
		}
		final := vector.FinalMetrics
		if final == nil {
			t.Fatal("missing finalMetrics")
		}
		snapshot := node.Snapshot()
		if snapshot.Requests != final.Requests || snapshot.Successes != final.Successes || snapshot.Failures != final.Failures {
			t.Fatalf("final counters = %+v, want %+v", snapshot, final)
		}
		if snapshot.ConsecutiveFailures != final.ConsecutiveFailures || snapshot.ConsecutiveSuccesses != final.ConsecutiveSuccesses {
			t.Fatalf("final consecutive = %+v, want %+v", snapshot, final)
		}
		if snapshot.State != final.State {
			t.Fatalf("final state = %s, want %s", snapshot.State, final.State)
		}
		if math.Abs(snapshot.LatencyEwmaMs-final.LatencyEwmaMs) >= 1e-6 {
			t.Fatalf("final latencyEwmaMs = %v, want %v", snapshot.LatencyEwmaMs, final.LatencyEwmaMs)
		}
		if math.Abs(snapshot.SuccessRate-final.SuccessRate) >= 1e-9 {
			t.Fatalf("final successRate = %v, want %v", snapshot.SuccessRate, final.SuccessRate)
		}
		if snapshot.CooldownUntil != nil {
			t.Fatalf("cooldownUntil should be cleared after half_open -> healthy, got %d", *snapshot.CooldownUntil)
		}
	})

	t.Run("scheduler-009-scoring", func(t *testing.T) {
		vector := findSchedulerVector(t, cases, "scheduler-009")
		scheduler := schedulerFromVector(t, vector, nil)
		for _, node := range scheduler.Nodes {
			want, ok := vector.ExpectedScores[node.ID]
			if !ok {
				t.Fatalf("missing expected score for %s", node.ID)
			}
			if got := node.Score(); math.Abs(got-want) >= 1e-9 {
				t.Fatalf("score(%s) = %.12f, want %.12f", node.ID, got, want)
			}
		}
		if got := nodeIDs(scheduler.Eligible(EligibilityOptions{})); !equalStrings(got, vector.ExpectedEligible) {
			t.Fatalf("eligible = %v, want %v", got, vector.ExpectedEligible)
		}
		auto, err := scheduler.Select(SelectOptions{Strategy: StrategyAuto, Now: now()})
		if err != nil || auto.ID != vector.ExpectedAuto {
			t.Fatalf("auto = %v (err %v), want %s", auto, err, vector.ExpectedAuto)
		}
		lowest, err := scheduler.Select(SelectOptions{Strategy: StrategyLowestLatency, Now: now()})
		if err != nil || lowest.ID != vector.ExpectedLowest {
			t.Fatalf("lowest_latency = %v (err %v), want %s", lowest, err, vector.ExpectedLowest)
		}
		highest, err := scheduler.Select(SelectOptions{Strategy: StrategyHighestSuccessRate, Now: now()})
		if err != nil || highest.ID != vector.ExpectedHighestRate {
			t.Fatalf("highest_success_rate = %v (err %v), want %s", highest, err, vector.ExpectedHighestRate)
		}
	})

	t.Run("scheduler-010-eligibility", func(t *testing.T) {
		vector := findSchedulerVector(t, cases, "scheduler-010")
		for caseIndex, requestCase := range vector.RequestCases {
			scheduler := schedulerFromVector(t, vector, nil)
			for _, raw := range vector.Nodes {
				if raw.Now == nil {
					t.Fatalf("vector node %s missing now", raw.ID)
				}
				scheduler.RefreshNode(raw.ID, *raw.Now)
			}
			region := ""
			if requestCase.Region != nil {
				region = *requestCase.Region
			}
			got := nodeIDs(scheduler.Eligible(EligibilityOptions{
				Region:           region,
				PreferredRegions: requestCase.PreferredRegions,
			}))
			if !equalStrings(got, requestCase.Expected) {
				t.Fatalf("requestCase %d (region=%q preferred=%v): eligible = %v, want %v", caseIndex, region, requestCase.PreferredRegions, got, requestCase.Expected)
			}
		}
	})

	t.Run("scheduler-011-lowest-latency-min-samples", func(t *testing.T) {
		vector := findSchedulerVector(t, cases, "scheduler-011")
		scheduler := schedulerFromVector(t, vector, nil)
		if scheduler.Config.MinSamples != *vector.MinSamples {
			t.Fatalf("minSamples = %d, want %d", scheduler.Config.MinSamples, *vector.MinSamples)
		}
		node, err := scheduler.Select(SelectOptions{Strategy: StrategyLowestLatency, Now: now()})
		if err != nil {
			t.Fatalf("select: %v", err)
		}
		if len(vector.Expected) != 1 || node.ID != vector.Expected[0] {
			t.Fatalf("lowest_latency = %s, want %v", node.ID, vector.Expected)
		}
	})
}

func lookUpProb(vector schedulerVector, id string) float64 {
	return vector.ExpectedProb[id]
}

func TestSchedulerSelectionStrategies(t *testing.T) {
	cfg := DefaultSchedulerConfig()
	cfg.MinSamples = 2
	clock := func() int64 { return 1000 }

	// random: rng clamping.
	for _, tc := range []struct {
		name string
		rng  float64
		want string
	}{
		{"zero", 0, "a"},
		{"mid", 0.5, "b"},
		{"almost-one", 0.999999, "c"},
		{"one-clamps", 1, "c"},
		{"negative-clamps", -3, "a"},
		{"nan-clamps", math.NaN(), "a"},
		{"inf-clamps", math.Inf(1), "a"},
	} {
		t.Run("random-"+tc.name, func(t *testing.T) {
			rng := tc.rng
			scheduler := NewScheduler(SchedulerOptions{
				Nodes:  []NodeInit{{ID: "c"}, {ID: "a"}, {ID: "b"}},
				Config: &cfg,
				RNG:    func() float64 { return rng },
				Clock:  clock,
			})
			node, err := scheduler.Select(SelectOptions{Strategy: StrategyRandom})
			if err != nil || node.ID != tc.want {
				t.Fatalf("random = %v (err %v), want %s", node, err, tc.want)
			}
		})
	}

	// weighted_random uses raw weights (above 100 too) and falls back to last.
	weighted := NewScheduler(SchedulerOptions{
		Nodes:  []NodeInit{{ID: "a", Weight: floatPtr(500)}, {ID: "b", Weight: floatPtr(500)}},
		Config: &cfg,
		RNG:    func() float64 { return 0.5 },
		Clock:  clock,
	})
	node, err := weighted.Select(SelectOptions{Strategy: StrategyWeightedRandom})
	if err != nil || node.ID != "b" {
		t.Fatalf("weighted_random rng 0.5 = %v (err %v), want b", node, err)
	}
	// target < cumulative: with target 0.5 * 1000 = 500, cumulative after a is 500, 500 < 500 false -> b.

	// Exploration fallback: no node has enough samples -> highest weight, tie smaller id.
	explore := NewScheduler(SchedulerOptions{
		Nodes:  []NodeInit{{ID: "b", Weight: floatPtr(80)}, {ID: "a", Weight: floatPtr(80)}, {ID: "c", Weight: floatPtr(50)}},
		Config: &cfg,
		Clock:  clock,
	})
	for _, strategy := range []Strategy{StrategyAuto, StrategyLowestLatency, StrategyHighestSuccessRate} {
		node, err := explore.Select(SelectOptions{Strategy: strategy})
		if err != nil || node.ID != "a" {
			t.Fatalf("%s without samples = %v (err %v), want a", strategy, node, err)
		}
	}

	// highest_success_rate tie-break order: rate, latency, weight, id.
	tieNodes := []NodeInit{
		{ID: "a", Weight: floatPtr(100), Metrics: &NodeMetricsInit{Requests: intPtr(4), Successes: intPtr(3), LatencyEwmaMs: floatPtr(100)}},
		{ID: "b", Weight: floatPtr(100), Metrics: &NodeMetricsInit{Requests: intPtr(4), Successes: intPtr(3), LatencyEwmaMs: floatPtr(50)}},
		{ID: "c", Weight: floatPtr(150), Metrics: &NodeMetricsInit{Requests: intPtr(4), Successes: intPtr(3), LatencyEwmaMs: floatPtr(50)}},
	}
	ties := NewScheduler(SchedulerOptions{Nodes: tieNodes, Config: &cfg, Clock: clock})
	node, err = ties.Select(SelectOptions{Strategy: StrategyHighestSuccessRate})
	if err != nil || node.ID != "c" {
		t.Fatalf("highest_success_rate tie = %v (err %v), want c", node, err)
	}

	// lowest_latency tie-break: latency, weight, id.
	lowestNodes := []NodeInit{
		{ID: "c", Weight: floatPtr(100), Metrics: &NodeMetricsInit{Requests: intPtr(4), Successes: intPtr(4), LatencyEwmaMs: floatPtr(10)}},
		{ID: "b", Weight: floatPtr(100), Metrics: &NodeMetricsInit{Requests: intPtr(4), Successes: intPtr(4), LatencyEwmaMs: floatPtr(10)}},
		{ID: "a", Weight: floatPtr(100), Metrics: &NodeMetricsInit{Requests: intPtr(4), Successes: intPtr(4), LatencyEwmaMs: floatPtr(20)}},
	}
	lowest := NewScheduler(SchedulerOptions{Nodes: lowestNodes, Config: &cfg, Clock: clock})
	node, err = lowest.Select(SelectOptions{Strategy: StrategyLowestLatency})
	if err != nil || node.ID != "b" {
		t.Fatalf("lowest_latency tie = %v (err %v), want b", node, err)
	}

	// auto tie-break by smaller id when scores are equal.
	autoNodes := []NodeInit{
		{ID: "z", Weight: floatPtr(100), Metrics: &NodeMetricsInit{Requests: intPtr(4), Successes: intPtr(4), LatencyEwmaMs: floatPtr(100), ConsecutiveSuccesses: intPtr(3)}},
		{ID: "m", Weight: floatPtr(100), Metrics: &NodeMetricsInit{Requests: intPtr(4), Successes: intPtr(4), LatencyEwmaMs: floatPtr(100), ConsecutiveSuccesses: intPtr(3)}},
	}
	auto := NewScheduler(SchedulerOptions{Nodes: autoNodes, Config: &cfg, Clock: clock})
	node, err = auto.Select(SelectOptions{Strategy: StrategyAuto})
	if err != nil || node.ID != "m" {
		t.Fatalf("auto tie = %v (err %v), want m", node, err)
	}

	// auto only considers nodes with enough samples for the score comparison.
	mixed := []NodeInit{
		{ID: "a", Weight: floatPtr(100), Metrics: &NodeMetricsInit{Requests: intPtr(1), Successes: intPtr(1), LatencyEwmaMs: floatPtr(1), ConsecutiveSuccesses: intPtr(5)}},
		{ID: "b", Weight: floatPtr(100), Metrics: &NodeMetricsInit{Requests: intPtr(4), Successes: intPtr(2), LatencyEwmaMs: floatPtr(900), ConsecutiveSuccesses: intPtr(0)}},
	}
	mixedScheduler := NewScheduler(SchedulerOptions{Nodes: mixed, Config: &cfg, Clock: clock})
	node, err = mixedScheduler.Select(SelectOptions{Strategy: StrategyAuto})
	if err != nil || node.ID != "b" {
		t.Fatalf("auto sampled-only = %v (err %v), want b", node, err)
	}

	// round_robin skips ineligible nodes naturally.
	rr := NewScheduler(SchedulerOptions{
		Nodes:  []NodeInit{{ID: "a"}, {ID: "b", Enabled: boolPtr(false)}, {ID: "c"}},
		Config: &cfg,
		Clock:  clock,
	})
	sequence := make([]string, 0, 4)
	for i := 0; i < 4; i++ {
		node, err := rr.Select(SelectOptions{Strategy: StrategyRoundRobin})
		if err != nil {
			t.Fatalf("round robin: %v", err)
		}
		sequence = append(sequence, node.ID)
	}
	if !equalStrings(sequence, []string{"a", "c", "a", "c"}) {
		t.Fatalf("round_robin sequence = %v", sequence)
	}
}

func TestSchedulerSelectErrors(t *testing.T) {
	clock := func() int64 { return 1000 }
	empty := NewScheduler(SchedulerOptions{Clock: clock})
	_, err := empty.Select(SelectOptions{})
	if !errors.Is(err, ErrNoHealthyNodes) {
		t.Fatalf("empty scheduler err = %v, want ErrNoHealthyNodes", err)
	}
	var proxyErr *ProxyError
	if !errors.As(err, &proxyErr) || proxyErr.Code != CodeNoHealthyNodes || proxyErr.HTTPStatus != 503 {
		t.Fatalf("empty scheduler error = %+v", proxyErr)
	}

	disabled := NewScheduler(SchedulerOptions{
		Nodes: []NodeInit{{ID: "a", Enabled: boolPtr(false)}, {ID: "b", Weight: floatPtr(0)}},
		Clock: clock,
	})
	if _, err := disabled.Select(SelectOptions{}); !errors.Is(err, ErrNoHealthyNodes) {
		t.Fatalf("disabled nodes err = %v, want ErrNoHealthyNodes", err)
	}

	one := NewScheduler(SchedulerOptions{Nodes: []NodeInit{{ID: "a"}}, Clock: clock})
	_, err = one.Select(SelectOptions{Strategy: Strategy("bogus")})
	if !errors.Is(err, ErrConfigError) {
		t.Fatalf("unknown strategy err = %v, want ErrConfigError", err)
	}

	// Affinity with an invalid strategy still picks by affinity first (parity with JS).
	affinityPick, err := one.Select(SelectOptions{Strategy: Strategy("bogus"), Affinity: true, SessionKey: "s", Hostname: "example.com"})
	if err != nil || affinityPick.ID != "a" {
		t.Fatalf("affinity select = %v (err %v)", affinityPick, err)
	}
	// Without a session key affinity falls through to the strategy, which is invalid.
	if _, err := one.Select(SelectOptions{Strategy: Strategy("bogus"), Affinity: true}); !errors.Is(err, ErrConfigError) {
		t.Fatalf("affinity without session key err = %v, want ErrConfigError", err)
	}
}

func TestSchedulerExcludeAndRegionBehaviour(t *testing.T) {
	clock := func() int64 { return 1000 }
	scheduler := NewScheduler(SchedulerOptions{
		Nodes: []NodeInit{
			{ID: "a", Region: strPtr("us-east-1")},
			{ID: "b", Region: strPtr("us-west-2")},
			{ID: "c", Region: strPtr("us-east-1")},
		},
		Clock: clock,
	})

	node, err := scheduler.Select(SelectOptions{Strategy: StrategyRoundRobin, ExcludeNodeID: "a"})
	if err != nil || node.ID != "b" {
		t.Fatalf("exclude a = %v (err %v), want b", node, err)
	}

	// Excluding the only eligible node falls back to reusing it.
	single := NewScheduler(SchedulerOptions{Nodes: []NodeInit{{ID: "only"}}, Clock: clock})
	node, err = single.Select(SelectOptions{Strategy: StrategyRoundRobin, ExcludeNodeID: "only"})
	if err != nil || node.ID != "only" {
		t.Fatalf("single node exclude fallback = %v (err %v), want only", node, err)
	}

	// Region filter is strict: none in region -> error even though other regions exist.
	if _, err := scheduler.Select(SelectOptions{Region: "eu-central-1"}); !errors.Is(err, ErrNoHealthyNodes) {
		t.Fatalf("empty region err = %v, want ErrNoHealthyNodes", err)
	}
	regionScheduler := NewScheduler(SchedulerOptions{
		Nodes: []NodeInit{
			{ID: "a", Region: strPtr("us-east-1")},
			{ID: "b", Region: strPtr("us-west-2")},
			{ID: "c", Region: strPtr("us-east-1")},
		},
		Clock: clock,
	})
	node, err = regionScheduler.Select(SelectOptions{Region: "us-east-1", Strategy: StrategyRoundRobin})
	if err != nil || node.ID != "a" {
		t.Fatalf("us-east-1 = %v (err %v), want a", node, err)
	}
	node, err = regionScheduler.Select(SelectOptions{Region: "us-east-1", Strategy: StrategyRoundRobin})
	if err != nil || node.ID != "c" {
		t.Fatalf("us-east-1 second = %v (err %v), want c", node, err)
	}
	// preferredRegions restricts when any candidate matches, otherwise keeps all.
	got := nodeIDs(scheduler.Eligible(EligibilityOptions{PreferredRegions: []string{"us-west-2"}}))
	if !equalStrings(got, []string{"b"}) {
		t.Fatalf("preferred us-west-2 = %v, want [b]", got)
	}
	got = nodeIDs(scheduler.Eligible(EligibilityOptions{PreferredRegions: []string{"ap-northeast-1"}}))
	if !equalStrings(got, []string{"a", "b", "c"}) {
		t.Fatalf("unmatched preferred regions = %v, want [a b c]", got)
	}
	// Region and preferredRegions combine: region first, then preferred.
	got = nodeIDs(scheduler.Eligible(EligibilityOptions{Region: "us-east-1", PreferredRegions: []string{"us-west-2"}}))
	if !equalStrings(got, []string{"a", "c"}) {
		t.Fatalf("region+preferred = %v, want [a c]", got)
	}
}

func TestSchedulerRefreshDisableAndNodeLookup(t *testing.T) {
	now := int64(5000)
	cfg := DefaultSchedulerConfig()
	cfg.CooldownMs = 1000
	scheduler := NewScheduler(SchedulerOptions{
		Nodes:  []NodeInit{{ID: "a", State: statePtr(StateOpen), CooldownUntil: int64Ptr(6000)}, {ID: "b"}},
		Config: &cfg,
	})
	if scheduler.Node("missing") != nil {
		t.Fatal("Node(missing) must return nil")
	}
	nodeA := scheduler.Node("a")
	nodeA.Refresh(5999)
	if nodeA.State != StateOpen {
		t.Fatalf("state before cooldown = %s, want open", nodeA.State)
	}
	scheduler.Refresh(6000)
	if nodeA.State != StateHalfOpen {
		t.Fatalf("state at cooldown = %s, want half_open", nodeA.State)
	}
	nodeA.Disable(now)
	if nodeA.State != StateDisabled || nodeA.CooldownUntil != nil {
		t.Fatalf("disable state = %s cooldown=%v", nodeA.State, nodeA.CooldownUntil)
	}
	if len(scheduler.Eligible(EligibilityOptions{})) != 1 {
		t.Fatal("disabled node must not be eligible")
	}
}

func statePtr(state NodeState) *NodeState { return &state }

func TestAffinityBucketDeterminism(t *testing.T) {
	if got := AffinityBucket("sess-1", "example.com", 1, 0); got != 0 {
		t.Fatalf("zero candidates bucket = %d, want 0", got)
	}
	if AffinityBucket("sess-1", "example.com", 1, 3) != AffinityBucket("sess-1", "EXAMPLE.COM.", 1, 3) {
		t.Fatal("hostname normalisation must not change the bucket")
	}
	if AffinityBucket("sess-1", "example.com", 1, 3) == AffinityBucket("sess-2", "example.com", 1, 3) &&
		AffinityBucket("sess-1", "example.com", 2, 3) == AffinityBucket("sess-1", "example.com", 1, 3) {
		t.Log("bucket collision across keys (allowed)")
	}
	// Bucket is always within range.
	for _, count := range []int{1, 2, 3, 7, 100} {
		for _, key := range []string{"", "s", "session-key-123"} {
			bucket := AffinityBucket(key, "a.example.com", 1, count)
			if bucket < 0 || bucket >= count {
				t.Fatalf("bucket %d out of range for %d", bucket, count)
			}
		}
	}
}

func TestMatchPolicyPrecedence(t *testing.T) {
	policies := []Policy{
		{Domain: "example.com", Match: "suffix"},
		{Domain: "a.b.example.com", Match: "suffix"},
		{Domain: "example.com", Match: "suffix"},
		{Domain: "api.example.com", Match: "exact"},
		{Domain: "api.example.com", Match: "exact"},
		{Domain: "", Match: "suffix"},
		{Match: "suffix"},
		{Domain: "other.org"},
	}
	if got := MatchPolicy(policies, "api.example.com"); got == nil || got.Match != "exact" {
		t.Fatalf("exact policy should win: %+v", got)
	}
	// First exact policy in file order wins.
	exactPolicies := []Policy{{Domain: "api.example.com", Match: "exact", TimeoutMs: 1111}, {Domain: "api.example.com", Match: "exact", TimeoutMs: 2222}}
	if got := MatchPolicy(exactPolicies, "api.example.com"); got == nil || got.TimeoutMs != 1111 {
		t.Fatalf("first exact should win: %+v", got)
	}
	// Longest suffix wins.
	if got := MatchPolicy(policies, "x.a.b.example.com"); got == nil || got.Domain != "a.b.example.com" {
		t.Fatalf("longest suffix: %+v", got)
	}
	// Default match is suffix; trailing dot / mixed case normalised.
	if got := MatchPolicy(policies, "WWW.EXAMPLE.COM."); got == nil || got.Domain != "example.com" || got.TimeoutMs != 0 {
		t.Fatalf("suffix default: %+v", got)
	}
	// DNS label boundary.
	for _, host := range []string{"notexample.com", "example.com.evil.org", "badexample.com"} {
		if got := MatchPolicy(policies, host); got != nil {
			t.Fatalf("%s unexpectedly matched %+v", host, got)
		}
	}
	// Equal-length suffix ties keep the first policy.
	tied := []Policy{{Domain: "example.com", Match: "suffix", TimeoutMs: 1}, {Domain: "example.com", Match: "suffix", TimeoutMs: 2}}
	if got := MatchPolicy(tied, "example.com"); got == nil || got.TimeoutMs != 1 {
		t.Fatalf("suffix tie should keep first: %+v", got)
	}
	if MatchPolicy(nil, "example.com") != nil {
		t.Fatal("nil policies must not match")
	}
}

func TestNodeRuntimeInitialisationAndDefaults(t *testing.T) {
	cfg := DefaultSchedulerConfig()
	node := NewNodeRuntime(NodeInit{ID: "n", Endpoint: "https://n.test"}, &cfg)
	if !node.Enabled || node.Weight != 100 || node.Region != nil || node.State != StateHealthy {
		t.Fatalf("defaults = %+v", node.ToNode())
	}
	if node.Window == nil || len(node.Window) != 0 || node.SuccessRate() != 0 {
		t.Fatalf("initial window = %v successRate=%v", node.Window, node.SuccessRate())
	}
	disabled := NewNodeRuntime(NodeInit{ID: "d", Enabled: boolPtr(false)}, &cfg)
	if disabled.State != StateDisabled {
		t.Fatalf("disabled state = %s", disabled.State)
	}
	// Failures default to requests - successes.
	derived := NewNodeRuntime(NodeInit{ID: "x", Requests: intPtr(10), Successes: intPtr(7)}, &cfg)
	if derived.Failures != 3 || len(derived.Window) != 10 || math.Abs(derived.SuccessRate()-0.7) > 1e-12 {
		t.Fatalf("derived failures = %d window=%d rate=%v", derived.Failures, len(derived.Window), derived.SuccessRate())
	}
	// Window reconstruction is capped by sampleWindow and fills from successes.
	smallCfg := cfg
	smallCfg.SampleWindow = 4
	capped := NewNodeRuntime(NodeInit{ID: "x", Requests: intPtr(10), Successes: intPtr(2)}, &smallCfg)
	if len(capped.Window) != 4 || math.Abs(capped.SuccessRate()-0.5) > 1e-12 {
		t.Fatalf("capped window = %v rate=%v", capped.Window, capped.SuccessRate())
	}
	filled := NewNodeRuntime(NodeInit{ID: "y", Requests: intPtr(10), Successes: intPtr(5)}, &smallCfg)
	if len(filled.Window) != 4 || math.Abs(filled.SuccessRate()-1) > 1e-12 {
		t.Fatalf("filled window = %v rate=%v", filled.Window, filled.SuccessRate())
	}
	// When requests > sampleWindow, the provided successRate shapes the window.
	shaped := NewNodeRuntime(NodeInit{
		ID:      "s",
		Metrics: &NodeMetricsInit{Requests: intPtr(200), Successes: intPtr(150), SuccessRate: floatPtr(0.25)},
	}, &cfg)
	if len(shaped.Window) != 100 {
		t.Fatalf("shaped window len = %d, want 100", len(shaped.Window))
	}
	if math.Abs(shaped.SuccessRate()-0.25) > 1e-12 {
		t.Fatalf("shaped successRate = %v, want 0.25", shaped.SuccessRate())
	}
	// Explicit window wins and metrics override flat fields.
	explicit := NewNodeRuntime(NodeInit{
		ID:      "e",
		State:   statePtr(StateDegraded),
		Metrics: &NodeMetricsInit{Requests: intPtr(2), Successes: intPtr(0), Window: []bool{true, false}, State: statePtr(StateHealthy)},
	}, &cfg)
	if len(explicit.Window) != 2 || explicit.SuccessRate() != 0.5 || explicit.Requests != 2 || explicit.State != StateHealthy {
		t.Fatalf("explicit init = %+v window=%v", explicit.Snapshot(), explicit.Window)
	}
	// Nil config falls back to defaults.
	fallback := NewNodeRuntime(NodeInit{ID: "f"}, nil)
	if fallback.Config == nil || fallback.Config.MinSamples != 5 {
		t.Fatalf("fallback config = %+v", fallback.Config)
	}
}

func TestNodeRuntimeHealthTransitionsAndEwma(t *testing.T) {
	cfg := DefaultSchedulerConfig()
	cfg.MinSamples = 2
	cfg.SampleWindow = 3
	cfg.CooldownMs = 100
	cfg.RecoverySuccesses = 2
	cfg.OpenAfterConsecutiveFailures = 2

	node := NewNodeRuntime(NodeInit{ID: "n"}, &cfg)
	// First success sets EWMA directly.
	node.RecordSuccess(100, 10)
	if node.LatencyEwmaMs != 100 {
		t.Fatalf("first EWMA = %v, want 100", node.LatencyEwmaMs)
	}
	if node.LastSuccessAt == nil || *node.LastSuccessAt != 10 {
		t.Fatalf("lastSuccessAt = %v", node.LastSuccessAt)
	}
	// Second success uses EWMA formula: 0.8*100 + 0.2*300 = 140.
	node.RecordSuccess(300, 20)
	if math.Abs(node.LatencyEwmaMs-140) > 1e-9 {
		t.Fatalf("EWMA = %v, want 140", node.LatencyEwmaMs)
	}
	if node.SuccessRate() != 1 || node.ConsecutiveSuccesses != 2 {
		t.Fatalf("after successes: rate=%v cs=%d", node.SuccessRate(), node.ConsecutiveSuccesses)
	}

	// One failure with rate 2/3 stays healthy.
	node.RecordFailure(30)
	if node.State != StateHealthy {
		t.Fatalf("state after first failure = %s, want healthy", node.State)
	}
	if node.ConsecutiveFailures != 1 || node.ConsecutiveSuccesses != 0 || node.LastFailureAt == nil || *node.LastFailureAt != 30 {
		t.Fatalf("failure counters = %+v", node.Snapshot())
	}
	// Second consecutive failure opens the circuit at now+cooldownMs.
	node.RecordFailure(40)
	if node.State != StateOpen || node.CooldownUntil == nil || *node.CooldownUntil != 140 {
		t.Fatalf("open state = %s cooldown=%v", node.State, node.CooldownUntil)
	}
	// Open stays open on further failures; newest 3 window entries are kept.
	node.RecordFailure(50)
	if node.State != StateOpen {
		t.Fatalf("open node changed state to %s", node.State)
	}
	if len(node.Window) != 3 || node.Window[0] || node.Window[1] || node.Window[2] || node.SuccessRate() != 0 {
		t.Fatalf("rolling window len=%d rate=%v", len(node.Window), node.SuccessRate())
	}
	// Refresh before cooldown keeps it open; at cooldown it becomes half_open.
	node.Refresh(139)
	if node.State != StateOpen {
		t.Fatalf("refresh before cooldown state = %s, want open", node.State)
	}
	node.Refresh(140)
	if node.State != StateHalfOpen {
		t.Fatalf("refresh state = %s, want half_open", node.State)
	}
	// A successful half_open probe closes the circuit.
	node.RecordSuccess(50, 150)
	if node.State != StateHealthy || node.CooldownUntil != nil {
		t.Fatalf("half_open success state=%s cooldown=%v", node.State, node.CooldownUntil)
	}
	// One failure at window rate 1/3 degrades the node; the next opens it (consecutive threshold 2).
	node.RecordFailure(160)
	if node.State != StateDegraded {
		t.Fatalf("state after failure at 160 = %s, want degraded", node.State)
	}
	node.RecordFailure(170)
	if node.State != StateOpen || node.CooldownUntil == nil || *node.CooldownUntil != 270 {
		t.Fatalf("state after failure at 170 = %s cooldown=%v, want open@270", node.State, node.CooldownUntil)
	}
	node.Refresh(270)
	if node.State != StateHalfOpen {
		t.Fatalf("refresh state = %s, want half_open", node.State)
	}
	// A failed half_open probe always re-opens the circuit.
	node.RecordFailure(300)
	if node.State != StateOpen || node.CooldownUntil == nil || *node.CooldownUntil != 400 {
		t.Fatalf("half_open failure state=%s cooldown=%v, want open@400", node.State, node.CooldownUntil)
	}

	// Degraded recovery requires window >= minSamples, rate >= threshold and
	// consecutiveSuccesses >= recoverySuccesses.
	recCfg := DefaultSchedulerConfig()
	recCfg.MinSamples = 2
	recCfg.SampleWindow = 4
	recCfg.CooldownMs = 100
	recCfg.RecoverySuccesses = 2
	recCfg.OpenAfterConsecutiveFailures = 3
	rec := NewNodeRuntime(NodeInit{ID: "r"}, &recCfg)
	rec.RecordSuccess(10, 1) // [T] rate 1
	rec.RecordFailure(2)     // [T,F] rate .5 -> healthy
	if rec.State != StateHealthy {
		t.Fatalf("setup state = %s, want healthy", rec.State)
	}
	rec.RecordFailure(3) // [T,F,F] len 3 >= 2, rate .333 < .5 -> degraded (cf 2 < 3)
	if rec.State != StateDegraded {
		t.Fatalf("state after second failure = %s, want degraded", rec.State)
	}
	rec.RecordSuccess(10, 4) // [T,F,F,T] rate .5, cs=1 < 2 -> degraded
	if rec.State != StateDegraded {
		t.Fatalf("state after 1 success = %s, want degraded", rec.State)
	}
	rec.RecordSuccess(10, 5) // window trimmed to [F,F,T,T] rate .5, cs=2 -> healthy
	if rec.State != StateHealthy {
		t.Fatalf("state after 2 successes = %s, want healthy", rec.State)
	}

	// Rate-based opening: len(window) >= minSamples and successRate < failureThreshold/2.
	rateCfg := DefaultSchedulerConfig()
	rateCfg.MinSamples = 2
	rateCfg.SampleWindow = 8
	rateCfg.CooldownMs = 100
	rateCfg.OpenAfterConsecutiveFailures = 10
	rated := NewNodeRuntime(NodeInit{ID: "x"}, &rateCfg)
	rated.RecordSuccess(10, 1)
	rated.RecordFailure(2) // [T,F] rate .5 -> healthy
	if rated.State != StateHealthy {
		t.Fatalf("rate node after 1 failure = %s, want healthy", rated.State)
	}
	rated.RecordFailure(3) // [T,F,F] rate .333 -> degraded
	if rated.State != StateDegraded {
		t.Fatalf("rate node after 2 failures = %s, want degraded", rated.State)
	}
	rated.RecordFailure(4) // [T,F,F,F] rate .25 not < .25 -> still degraded
	if rated.State != StateDegraded {
		t.Fatalf("rate node after 3 failures = %s, want degraded", rated.State)
	}
	rated.RecordFailure(5) // [T,F,F,F,F] rate .2 < .25 -> open at 105
	if rated.State != StateOpen || rated.CooldownUntil == nil || *rated.CooldownUntil != 105 {
		t.Fatalf("rate node after 4 failures = %s cooldown=%v, want open@105", rated.State, rated.CooldownUntil)
	}

	// Disabled nodes ignore transitions.
	dis := NewNodeRuntime(NodeInit{ID: "d", Enabled: boolPtr(false)}, &cfg)
	dis.RecordSuccess(1, 1)
	dis.RecordFailure(2)
	if dis.State != StateDisabled {
		t.Fatalf("disabled node state = %s", dis.State)
	}
}

func TestNodeRuntimeScoreClamping(t *testing.T) {
	cfg := DefaultSchedulerConfig()
	cfg.BetaAlpha = 0
	cfg.BetaBeta = 0
	cfg.RecoverySuccesses = 2
	node := NewNodeRuntime(NodeInit{ID: "n", Weight: floatPtr(500)}, &cfg)
	node.Requests = 2
	node.Successes = 2
	node.LatencyEwmaMs = 0 // falls back to targetLatencyMs -> exp(-1)
	node.ConsecutiveSuccesses = 5
	score := node.Score()
	expected := 0.45*1 + 0.30*math.Exp(-1) + 0.15*1 + 0.10*1
	if math.Abs(score-expected) > 1e-12 {
		t.Fatalf("score = %v, want %v", score, expected)
	}
	// Weight below 0 clamps to 0 in the score, while raw weight stays available.
	negative := NewNodeRuntime(NodeInit{ID: "x", Weight: floatPtr(-10)}, &cfg)
	zero := negative.Score()
	cfgZero := cfg
	cfgZero.BetaAlpha = 0
	cfgZero.BetaBeta = 0
	if got := zero; got < 0 || got > 1 {
		t.Fatalf("score out of range: %v", got)
	}
	if negative.Weight != -10 {
		t.Fatalf("raw weight mutated: %v", negative.Weight)
	}
}
