package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"

	sp "github.com/dahaha-365/spider-proxy/packages/sdk-go"
)

func failf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "contract scheduler (go) FAILED: "+format+"\n", args...)
	os.Exit(1)
}

func check(cond bool, format string, args ...any) {
	if !cond {
		failf(format, args...)
	}
}

func repoRoot() string {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		failf("runtime.Caller failed")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", "..", ".."))
}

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

type vector struct {
	ID               string             `json:"id"`
	Kind             string             `json:"kind"`
	Strategy         sp.Strategy        `json:"strategy"`
	Nodes            []sp.NodeInit      `json:"nodes"`
	Expected         stringList         `json:"expected"`
	ExpectedEligible []string           `json:"expectedEligible"`
	ExpectedProb     map[string]float64 `json:"expectedProbabilities"`
	RNGValues        []float64          `json:"rngValues"`
	SessionKey       string             `json:"sessionKey"`
	Domain           string             `json:"domain"`
	PolicyVersion    int                `json:"policyVersion"`
	ExpectedBucket   *int               `json:"expectedBucket"`
	Policies         []sp.Policy        `json:"policies"`
	Cases            []struct {
		Hostname string  `json:"hostname"`
		Expected *string `json:"expected"`
	} `json:"cases"`
	Config json.RawMessage `json:"config"`
	Steps  []struct {
		Op            string       `json:"op"`
		LatencyMs     float64      `json:"latencyMs"`
		Now           int64        `json:"now"`
		ExpectedState sp.NodeState `json:"expectedState"`
	} `json:"steps"`
	FinalMetrics *struct {
		Requests             int          `json:"requests"`
		Successes            int          `json:"successes"`
		Failures             int          `json:"failures"`
		ConsecutiveFailures  int          `json:"consecutiveFailures"`
		ConsecutiveSuccesses int          `json:"consecutiveSuccesses"`
		State                sp.NodeState `json:"state"`
		LatencyEwmaMs        float64      `json:"latencyEwmaMs"`
		SuccessRate          float64      `json:"successRate"`
	} `json:"finalMetrics"`
	ExpectedScores      map[string]float64 `json:"expectedScores"`
	ExpectedAuto        string             `json:"expectedAuto"`
	ExpectedLowest      string             `json:"expectedLowestLatency"`
	ExpectedHighestRate string             `json:"expectedHighestSuccessRate"`
	MinSamples          *int               `json:"minSamples"`
	RequestCases        []struct {
		Region           *string  `json:"region"`
		PreferredRegions []string `json:"preferredRegions"`
		Expected         []string `json:"expected"`
	} `json:"requestCases"`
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

func nodeIDs(nodes []*sp.NodeRuntime) []string {
	out := make([]string, 0, len(nodes))
	for _, node := range nodes {
		out = append(out, node.ID)
	}
	return out
}

func configOf(v vector) sp.SchedulerConfig {
	cfg := sp.DefaultSchedulerConfig()
	if len(v.Config) > 0 && string(bytes.TrimSpace(v.Config)) != "null" {
		if err := json.Unmarshal(v.Config, &cfg); err != nil {
			failf("%s config: %v", v.ID, err)
		}
	}
	if v.MinSamples != nil {
		cfg.MinSamples = *v.MinSamples
	}
	return cfg
}

func schedulerOf(v vector, rng func() float64) *sp.Scheduler {
	cfg := configOf(v)
	return sp.NewScheduler(sp.SchedulerOptions{
		Nodes:  v.Nodes,
		Config: &cfg,
		RNG:    rng,
		Clock:  func() int64 { return 1000 },
	})
}

func now() *int64 {
	value := int64(1000)
	return &value
}

func main() {
	data, err := os.ReadFile(filepath.Join(repoRoot(), "packages", "protocol", "test-vectors", "scheduler.json"))
	check(err == nil, "read scheduler.json: %v", err)
	var file struct {
		Version int      `json:"version"`
		Cases   []vector `json:"cases"`
	}
	check(json.Unmarshal(data, &file) == nil, "parse scheduler.json")
	check(file.Version == 1 && len(file.Cases) > 0, "unexpected scheduler vector file")

	checks := 0
	counted := 0
	for _, v := range file.Cases {
		counted++
		switch {
		case v.ID == "scheduler-001":
			scheduler := schedulerOf(v, nil)
			picked := make([]string, 0, len(v.Expected))
			for range v.Expected {
				node, err := scheduler.Select(sp.SelectOptions{Strategy: v.Strategy, Now: now()})
				check(err == nil, "%s select: %v", v.ID, err)
				picked = append(picked, node.ID)
			}
			check(equalStrings(picked, v.Expected), "%s round_robin = %v, want %v", v.ID, picked, v.Expected)
			checks++

		case v.ID == "scheduler-002":
			scheduler := schedulerOf(v, nil)
			got := nodeIDs(scheduler.Eligible(sp.EligibilityOptions{}))
			check(equalStrings(got, v.ExpectedEligible), "%s eligible = %v, want %v", v.ID, got, v.ExpectedEligible)
			checks++

		case v.ID == "scheduler-003":
			weightOf := func(node sp.NodeInit) float64 {
				if node.Weight != nil {
					return *node.Weight
				}
				return 100
			}
			total := 0.0
			for _, node := range v.Nodes {
				total += weightOf(node)
			}
			for _, node := range v.Nodes {
				prob := weightOf(node) / total
				check(math.Abs(prob-v.ExpectedProb[node.ID]) < 1e-12, "%s probability %s = %v, want %v", v.ID, node.ID, prob, v.ExpectedProb[node.ID])
			}
			low := 0.249
			lowScheduler := schedulerOf(v, func() float64 { return low })
			node, err := lowScheduler.Select(sp.SelectOptions{Strategy: v.Strategy, Now: now()})
			check(err == nil && node.ID == "a", "%s rng 0.249 picked %v (err %v), want a", v.ID, node, err)
			high := 0.25
			highScheduler := schedulerOf(v, func() float64 { return high })
			node, err = highScheduler.Select(sp.SelectOptions{Strategy: v.Strategy, Now: now()})
			check(err == nil && node.ID == "b", "%s rng 0.25 picked %v (err %v), want b", v.ID, node, err)
			checks++

		case v.Kind == "selection" && len(v.RNGValues) > 0:
			index := 0
			scheduler := schedulerOf(v, func() float64 {
				value := v.RNGValues[index%len(v.RNGValues)]
				index++
				return value
			})
			picked := make([]string, 0, len(v.RNGValues))
			for range v.RNGValues {
				node, err := scheduler.Select(sp.SelectOptions{Strategy: v.Strategy, Now: now()})
				check(err == nil, "%s select: %v", v.ID, err)
				picked = append(picked, node.ID)
			}
			check(equalStrings(picked, v.Expected), "%s selection = %v, want %v", v.ID, picked, v.Expected)
			checks++

		case v.Kind == "selection":
			scheduler := schedulerOf(v, nil)
			node, err := scheduler.Select(sp.SelectOptions{Strategy: v.Strategy, Now: now()})
			check(err == nil, "%s select: %v", v.ID, err)
			check(len(v.Expected) == 1 && node.ID == v.Expected[0], "%s selection = %s, want %v", v.ID, node.ID, v.Expected)
			checks++

		case v.Kind == "affinity" || v.Kind == "affinity_remap":
			scheduler := schedulerOf(v, nil)
			eligible := scheduler.Eligible(sp.EligibilityOptions{})
			bucket := sp.AffinityBucket(v.SessionKey, v.Domain, v.PolicyVersion, len(eligible))
			if v.ExpectedBucket != nil {
				check(bucket == *v.ExpectedBucket, "%s bucket = %d, want %d", v.ID, bucket, *v.ExpectedBucket)
			}
			node, err := scheduler.Select(sp.SelectOptions{
				Strategy:      v.Strategy,
				SessionKey:    v.SessionKey,
				Hostname:      v.Domain,
				PolicyVersion: v.PolicyVersion,
				Affinity:      true,
				Now:           now(),
			})
			check(err == nil, "%s select: %v", v.ID, err)
			check(len(v.Expected) == 1 && node.ID == v.Expected[0], "%s affinity = %s, want %v", v.ID, node.ID, v.Expected)
			checks++

		case v.Kind == "policy_match":
			for _, entry := range v.Cases {
				matched := sp.MatchPolicy(v.Policies, entry.Hostname)
				var got *string
				if matched != nil {
					domain := matched.Domain
					got = &domain
				}
				if entry.Expected == nil {
					check(got == nil, "%s %s matched %v, want nil", v.ID, entry.Hostname, got)
				} else {
					check(got != nil && *got == *entry.Expected, "%s %s matched %v, want %s", v.ID, entry.Hostname, got, *entry.Expected)
				}
				checks++
			}

		case v.Kind == "health":
			cfg := configOf(v)
			enabled := true
			scheduler := sp.NewScheduler(sp.SchedulerOptions{
				Nodes:  []sp.NodeInit{{ID: "n", Enabled: &enabled}},
				Config: &cfg,
			})
			node := scheduler.Node("n")
			check(node != nil, "%s node n missing", v.ID)
			for i, step := range v.Steps {
				switch step.Op {
				case "success":
					node.RecordSuccess(step.LatencyMs, step.Now)
				case "failure":
					node.RecordFailure(step.Now)
				case "refresh":
					node.Refresh(step.Now)
				default:
					failf("%s step %d unknown op %q", v.ID, i, step.Op)
				}
				check(node.State == step.ExpectedState, "%s step %d (%s @%d): state = %s, want %s", v.ID, i, step.Op, step.Now, node.State, step.ExpectedState)
				checks++
			}
			check(v.FinalMetrics != nil, "%s missing finalMetrics", v.ID)
			snapshot := node.Snapshot()
			final := v.FinalMetrics
			check(snapshot.Requests == final.Requests && snapshot.Successes == final.Successes && snapshot.Failures == final.Failures, "%s final counters = %d/%d/%d, want %d/%d/%d", v.ID, snapshot.Requests, snapshot.Successes, snapshot.Failures, final.Requests, final.Successes, final.Failures)
			check(snapshot.ConsecutiveFailures == final.ConsecutiveFailures && snapshot.ConsecutiveSuccesses == final.ConsecutiveSuccesses, "%s final consecutive = %d/%d, want %d/%d", v.ID, snapshot.ConsecutiveFailures, snapshot.ConsecutiveSuccesses, final.ConsecutiveFailures, final.ConsecutiveSuccesses)
			check(snapshot.State == final.State, "%s final state = %s, want %s", v.ID, snapshot.State, final.State)
			check(math.Abs(snapshot.LatencyEwmaMs-final.LatencyEwmaMs) < 1e-6, "%s final latencyEwmaMs = %v, want %v", v.ID, snapshot.LatencyEwmaMs, final.LatencyEwmaMs)
			check(math.Abs(snapshot.SuccessRate-final.SuccessRate) < 1e-9, "%s final successRate = %v, want %v", v.ID, snapshot.SuccessRate, final.SuccessRate)
			checks += 5

		case v.Kind == "scoring":
			scheduler := schedulerOf(v, nil)
			for _, node := range scheduler.Nodes {
				want, ok := v.ExpectedScores[node.ID]
				check(ok, "%s missing expected score for %s", v.ID, node.ID)
				check(math.Abs(node.Score()-want) < 1e-9, "%s score(%s) = %.12f, want %.12f", v.ID, node.ID, node.Score(), want)
				checks++
			}
			got := nodeIDs(scheduler.Eligible(sp.EligibilityOptions{}))
			check(equalStrings(got, v.ExpectedEligible), "%s eligible = %v, want %v", v.ID, got, v.ExpectedEligible)
			auto, err := scheduler.Select(sp.SelectOptions{Strategy: sp.StrategyAuto, Now: now()})
			check(err == nil && auto.ID == v.ExpectedAuto, "%s auto = %v (err %v), want %s", v.ID, auto, err, v.ExpectedAuto)
			lowest, err := scheduler.Select(sp.SelectOptions{Strategy: sp.StrategyLowestLatency, Now: now()})
			check(err == nil && lowest.ID == v.ExpectedLowest, "%s lowest_latency = %v (err %v), want %s", v.ID, lowest, err, v.ExpectedLowest)
			highest, err := scheduler.Select(sp.SelectOptions{Strategy: sp.StrategyHighestSuccessRate, Now: now()})
			check(err == nil && highest.ID == v.ExpectedHighestRate, "%s highest_success_rate = %v (err %v), want %s", v.ID, highest, err, v.ExpectedHighestRate)
			checks += 4

		case v.Kind == "eligibility":
			for caseIndex, requestCase := range v.RequestCases {
				scheduler := schedulerOf(v, nil)
				for _, raw := range v.Nodes {
					check(raw.Now != nil, "%s node %s missing now", v.ID, raw.ID)
					scheduler.RefreshNode(raw.ID, *raw.Now)
				}
				region := ""
				if requestCase.Region != nil {
					region = *requestCase.Region
				}
				got := nodeIDs(scheduler.Eligible(sp.EligibilityOptions{
					Region:           region,
					PreferredRegions: requestCase.PreferredRegions,
				}))
				check(equalStrings(got, requestCase.Expected), "%s case %d (region=%q preferred=%v): eligible = %v, want %v", v.ID, caseIndex, region, requestCase.PreferredRegions, got, requestCase.Expected)
				checks++
			}

		default:
			failf("unhandled scheduler vector %s kind=%q", v.ID, v.Kind)
		}
	}
	fmt.Printf("ok scheduler (go): %d checks passed across %d vectors\n", checks, counted)
}
