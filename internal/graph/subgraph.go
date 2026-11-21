package graph

import "slices"

// Closure returns ids plus every node they depend on, transitively.
func (g *Graph) Closure(ids []string) map[string]bool {
	seen := map[string]bool{}
	queue := slices.Clone(ids)
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		if seen[id] {
			continue
		}
		seen[id] = true
		if node, ok := g.Nodes[id]; ok {
			queue = append(queue, node.Deps...)
		}
	}
	return seen
}

// Dependents returns every node that depends on one of ids, transitively,
// not including ids themselves.
func (g *Graph) Dependents(ids map[string]bool) map[string]bool {
	reverse := map[string][]string{}
	for _, node := range g.Nodes {
		for _, dep := range node.Deps {
			reverse[dep] = append(reverse[dep], node.ID)
		}
	}
	found := map[string]bool{}
	queue := []string{}
	for id := range ids {
		queue = append(queue, id)
	}
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		for _, dependent := range reverse[id] {
			if !found[dependent] && !ids[dependent] {
				found[dependent] = true
				queue = append(queue, dependent)
			}
		}
	}
	return found
}

// Subgraph keeps only the nodes in keep, in the same order. Edges to
// dropped nodes are removed; the caller keeps every dependency it needs.
func (g *Graph) Subgraph(keep map[string]bool) *Graph {
	sub := &Graph{Nodes: map[string]*Node{}}
	for _, id := range g.Order {
		if !keep[id] {
			continue
		}
		node := *g.Nodes[id]
		node.Deps = slices.DeleteFunc(slices.Clone(node.Deps), func(dep string) bool { return !keep[dep] })
		sub.Nodes[id] = &node
		sub.Order = append(sub.Order, id)
	}
	for _, id := range g.Roots {
		if keep[id] {
			sub.Roots = append(sub.Roots, id)
		}
	}
	return sub
}
