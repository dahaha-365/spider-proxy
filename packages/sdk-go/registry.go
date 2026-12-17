package spiderproxy

// NodeRegistry wraps a Scheduler and exposes node configuration and health
// snapshots for one client.
type NodeRegistry struct {
	scheduler *Scheduler
}

// NewNodeRegistry builds a registry from node initialisers.
func NewNodeRegistry(nodes []NodeInit, config SchedulerConfig, rng func() float64, clock func() int64) *NodeRegistry {
	return &NodeRegistry{
		scheduler: NewScheduler(SchedulerOptions{
			Nodes:  nodes,
			Config: &config,
			RNG:    rng,
			Clock:  clock,
		}),
	}
}

// Scheduler returns the underlying scheduler.
func (r *NodeRegistry) Scheduler() *Scheduler { return r.scheduler }

// Nodes returns the static node configurations in file order.
func (r *NodeRegistry) Nodes() []ProxyNode {
	out := make([]ProxyNode, 0, len(r.scheduler.Nodes))
	for _, node := range r.scheduler.Nodes {
		out = append(out, node.ToNode())
	}
	return out
}

// Health returns health snapshots in node order.
func (r *NodeRegistry) Health() []NodeHealth {
	out := make([]NodeHealth, 0, len(r.scheduler.Nodes))
	for _, node := range r.scheduler.Nodes {
		out = append(out, node.Snapshot())
	}
	return out
}

// Select picks a node according to opts.
func (r *NodeRegistry) Select(opts SelectOptions) (*NodeRuntime, error) {
	return r.scheduler.Select(opts)
}

// Find returns the runtime for nodeID, or nil.
func (r *NodeRegistry) Find(nodeID string) *NodeRuntime {
	return r.scheduler.Node(nodeID)
}

// Refresh refreshes every node's cooldown state at now.
func (r *NodeRegistry) Refresh(now int64) {
	r.scheduler.Refresh(now)
}
