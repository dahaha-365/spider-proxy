package spiderproxy

import (
	"math"
	"math/rand"
	"sort"
	"time"
)

// SchedulerOptions configures a Scheduler.
type SchedulerOptions struct {
	Nodes  []NodeInit
	Config *SchedulerConfig
	RNG    func() float64
	Clock  func() int64
}

// Scheduler owns node runtimes and performs deterministic node selection. It
// is not safe for concurrent use; SpiderProxy serialises access internally.
type Scheduler struct {
	Config SchedulerConfig
	Nodes  []*NodeRuntime
	rng    func() float64
	clock  func() int64
	cursor int
}

// NewScheduler builds a scheduler from node initialisers. A nil Config selects
// the protocol defaults; a nil RNG uses math/rand and a nil Clock uses the
// wall clock in Unix milliseconds.
func NewScheduler(opts SchedulerOptions) *Scheduler {
	config := DefaultSchedulerConfig()
	if opts.Config != nil {
		config = *opts.Config
	}
	rng := opts.RNG
	if rng == nil {
		rng = rand.Float64
	}
	clock := opts.Clock
	if clock == nil {
		clock = nowMillis
	}
	scheduler := &Scheduler{
		Config: config,
		rng:    rng,
		clock:  clock,
	}
	scheduler.Nodes = make([]*NodeRuntime, 0, len(opts.Nodes))
	for _, init := range opts.Nodes {
		scheduler.Nodes = append(scheduler.Nodes, NewNodeRuntime(init, &scheduler.Config))
	}
	return scheduler
}

func nowMillis() int64 {
	return time.Now().UnixMilli()
}

// Refresh refreshes every node's cooldown state at now.
func (s *Scheduler) Refresh(now int64) {
	for _, node := range s.Nodes {
		node.Refresh(now)
	}
}

// RefreshNode refreshes the cooldown state of one node at now.
func (s *Scheduler) RefreshNode(nodeID string, now int64) {
	if node := s.Node(nodeID); node != nil {
		node.Refresh(now)
	}
}

// Node returns the runtime for nodeID, or nil.
func (s *Scheduler) Node(nodeID string) *NodeRuntime {
	for _, node := range s.Nodes {
		if node.ID == nodeID {
			return node
		}
	}
	return nil
}

// Cursor returns the current round_robin cursor.
func (s *Scheduler) Cursor() int { return s.cursor }

// EligibilityOptions filters the eligible node set.
type EligibilityOptions struct {
	Region           string
	PreferredRegions []string
	ExcludeNodeID    string
	// Now, when non-nil, refreshes every node's cooldown state first.
	Now *int64
}

// SelectOptions configures node selection for one attempt.
type SelectOptions struct {
	Strategy         Strategy
	Region           string
	PreferredRegions []string
	ExcludeNodeID    string
	SessionKey       string
	Hostname         string
	PolicyVersion    int
	Affinity         bool
	// Now, when non-nil, overrides the scheduler clock for refresh/selection.
	Now *int64
}

func isEligibleState(state NodeState) bool {
	return state == StateHealthy || state == StateDegraded || state == StateHalfOpen
}

// Eligible returns eligible nodes ordered by id ascending (byte-wise UTF-8)
// after region and preferred-region filtering.
func (s *Scheduler) Eligible(opts EligibilityOptions) []*NodeRuntime {
	if opts.Now != nil {
		s.Refresh(*opts.Now)
	}
	candidates := make([]*NodeRuntime, 0, len(s.Nodes))
	for _, node := range s.Nodes {
		if !node.Enabled || node.Weight <= 0 || !isEligibleState(node.State) {
			continue
		}
		if opts.ExcludeNodeID != "" && node.ID == opts.ExcludeNodeID {
			continue
		}
		candidates = append(candidates, node)
	}
	if opts.Region != "" {
		filtered := make([]*NodeRuntime, 0, len(candidates))
		for _, node := range candidates {
			if node.Region != nil && *node.Region == opts.Region {
				filtered = append(filtered, node)
			}
		}
		candidates = filtered
	}
	if len(opts.PreferredRegions) > 0 {
		preferred := make([]*NodeRuntime, 0, len(candidates))
		for _, node := range candidates {
			if node.Region != nil && containsString(opts.PreferredRegions, *node.Region) {
				preferred = append(preferred, node)
			}
		}
		if len(preferred) > 0 {
			candidates = preferred
		}
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		return candidates[i].ID < candidates[j].ID
	})
	return candidates
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func containsInt(values []int, target int) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

// Select picks one node for an attempt. When ExcludeNodeID removes every
// candidate, selection is retried without the exclusion so the only remaining
// node can be reused; if no node is eligible at all, a *ProxyError with code
// NO_HEALTHY_NODES is returned (never a direct bypass).
func (s *Scheduler) Select(opts SelectOptions) (*NodeRuntime, error) {
	now := s.clock()
	if opts.Now != nil {
		now = *opts.Now
	}
	s.Refresh(now)

	candidates := s.Eligible(EligibilityOptions{
		Region:           opts.Region,
		PreferredRegions: opts.PreferredRegions,
		ExcludeNodeID:    opts.ExcludeNodeID,
	})
	if len(candidates) == 0 && opts.ExcludeNodeID != "" {
		candidates = s.Eligible(EligibilityOptions{
			Region:           opts.Region,
			PreferredRegions: opts.PreferredRegions,
		})
	}
	if len(candidates) == 0 {
		return nil, noHealthyNodesError()
	}

	if opts.Affinity && opts.SessionKey != "" {
		version := opts.PolicyVersion
		if version <= 0 {
			version = 1
		}
		bucket := AffinityBucket(opts.SessionKey, opts.Hostname, version, len(candidates))
		return candidates[bucket], nil
	}

	strategy := opts.Strategy
	if strategy == "" {
		strategy = StrategyAuto
	}
	return s.selectByStrategy(strategy, candidates)
}

func normalizeRng(value float64) float64 {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return 0
	}
	if value <= 0 {
		return 0
	}
	if value >= 1 {
		return 1
	}
	return value
}

func sortedCopy(nodes []*NodeRuntime, less func(a, b *NodeRuntime) bool) []*NodeRuntime {
	out := make([]*NodeRuntime, len(nodes))
	copy(out, nodes)
	sort.SliceStable(out, func(i, j int) bool { return less(out[i], out[j]) })
	return out
}

func highestWeight(nodes []*NodeRuntime) *NodeRuntime {
	return sortedCopy(nodes, func(a, b *NodeRuntime) bool {
		if a.Weight != b.Weight {
			return a.Weight > b.Weight
		}
		return a.ID < b.ID
	})[0]
}

func filterSampled(nodes []*NodeRuntime) []*NodeRuntime {
	sampled := make([]*NodeRuntime, 0, len(nodes))
	for _, node := range nodes {
		if node.EnoughSamples() {
			sampled = append(sampled, node)
		}
	}
	return sampled
}

func (s *Scheduler) selectByStrategy(strategy Strategy, candidates []*NodeRuntime) (*NodeRuntime, error) {
	if !IsStrategy(strategy) {
		return nil, configErrorf("unknown scheduling strategy: %s", string(strategy))
	}
	if len(candidates) == 0 {
		return nil, noHealthyNodesError()
	}
	sorted := sortedCopy(candidates, func(a, b *NodeRuntime) bool { return a.ID < b.ID })

	switch strategy {
	case StrategyRoundRobin:
		index := s.cursor % len(sorted)
		s.cursor++
		return sorted[index], nil
	case StrategyRandom:
		value := normalizeRng(s.rng())
		index := int(math.Floor(value * float64(len(sorted))))
		if index < 0 {
			index = 0
		}
		if index >= len(sorted) {
			index = len(sorted) - 1
		}
		return sorted[index], nil
	case StrategyWeightedRandom:
		total := 0.0
		for _, node := range sorted {
			total += node.Weight
		}
		target := normalizeRng(s.rng()) * total
		cumulative := 0.0
		for _, node := range sorted {
			cumulative += node.Weight
			if target < cumulative {
				return node, nil
			}
		}
		return sorted[len(sorted)-1], nil
	case StrategyLowestLatency:
		sampled := filterSampled(sorted)
		if len(sampled) > 0 {
			return sortedCopy(sampled, func(a, b *NodeRuntime) bool {
				if a.LatencyEwmaMs != b.LatencyEwmaMs {
					return a.LatencyEwmaMs < b.LatencyEwmaMs
				}
				if a.Weight != b.Weight {
					return a.Weight > b.Weight
				}
				return a.ID < b.ID
			})[0], nil
		}
		return highestWeight(sorted), nil
	case StrategyHighestSuccessRate:
		sampled := filterSampled(sorted)
		if len(sampled) > 0 {
			return sortedCopy(sampled, func(a, b *NodeRuntime) bool {
				rateA, rateB := a.SuccessRate(), b.SuccessRate()
				if rateA != rateB {
					return rateA > rateB
				}
				if a.LatencyEwmaMs != b.LatencyEwmaMs {
					return a.LatencyEwmaMs < b.LatencyEwmaMs
				}
				if a.Weight != b.Weight {
					return a.Weight > b.Weight
				}
				return a.ID < b.ID
			})[0], nil
		}
		return highestWeight(sorted), nil
	case StrategyAuto:
		sampled := filterSampled(sorted)
		if len(sampled) == 0 {
			return highestWeight(sorted), nil
		}
		return sortedCopy(sampled, func(a, b *NodeRuntime) bool {
			scoreA, scoreB := a.Score(), b.Score()
			if scoreA != scoreB {
				return scoreA > scoreB
			}
			return a.ID < b.ID
		})[0], nil
	}
	return nil, configErrorf("unknown scheduling strategy: %s", string(strategy))
}
