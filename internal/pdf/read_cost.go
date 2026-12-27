package pdf

import "math"

// readCost is what a read took from the budgets of its walker. Whoever uses a kept
// result pays it again, so that what was read before does not change where a limit ends
// a read.
type readCost struct {
	nodes, steps int
	bytes        int // of objects, scanned after the last step for them
}

// meter measures the cost of one read.
type meter struct {
	w           *walker
	nodes, left int
	bytes       int
}

// measure starts to count. A walker without a content read gets a counter that never
// ends, until cost is called.
func (w *walker) measure() meter {
	if w.work == nil {
		m := meter{w: w, nodes: w.nodes, left: math.MaxInt}
		w.work = &contentWork{steps: &ContentSteps{Left: math.MaxInt}}
		w.metered = true
		return m
	}
	return meter{w: w, nodes: w.nodes, left: w.work.steps.Left, bytes: w.work.bytes}
}

// cost ends the count. It has no meaning when the read failed.
func (m meter) cost() readCost {
	c := readCost{nodes: m.w.nodes - m.nodes, steps: m.left - m.w.work.steps.Left, bytes: m.w.work.bytes - m.bytes}
	if c.bytes < 0 { // a step was made of bytes from before
		c.bytes += objectBytesPerStep
		c.steps--
	}
	if m.w.metered {
		m.w.work, m.w.metered = nil, false
	}
	return c
}

// pay takes the cost of a kept result. It reports false, and takes nothing, when a limit
// or the end of the context could stop the read: then it has to be done.
func (w *walker) pay(c readCost) bool {
	if w.ctx.Err() != nil || c.nodes > w.limits.Nodes-w.nodes {
		return false
	}
	if w.work != nil {
		if w.work.stopped != nil || w.work.steps.Left <= c.steps {
			return false
		}
		w.work.steps.Left -= c.steps
		if w.work.bytes += c.bytes; w.work.bytes >= objectBytesPerStep {
			w.work.bytes -= objectBytesPerStep
			w.work.steps.Left--
		}
	}
	w.nodes += c.nodes
	return true
}
