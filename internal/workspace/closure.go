package workspace

import "slices"

// Dependencies returns the workspace packages that name depends on,
// directly or transitively, sorted. It excludes name itself.
func (workspace *Workspace) Dependencies(name string) []string {
	return workspace.closure(name, func(pkg *Package) []string { return pkg.Deps })
}

// Dependents returns the workspace packages that depend on name, directly or
// transitively, sorted. It excludes name itself.
func (workspace *Workspace) Dependents(name string) []string {
	reverse := map[string][]string{}
	for _, pkg := range workspace.Packages {
		for _, dep := range pkg.Deps {
			reverse[dep] = append(reverse[dep], pkg.Name)
		}
	}
	return workspace.closure(name, func(pkg *Package) []string { return reverse[pkg.Name] })
}

func (workspace *Workspace) closure(name string, next func(*Package) []string) []string {
	visited := map[string]bool{name: true}
	queue := []string{name}
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		pkg, ok := workspace.byName[current]
		if !ok {
			continue
		}
		for _, neighbour := range next(pkg) {
			if !visited[neighbour] {
				visited[neighbour] = true
				queue = append(queue, neighbour)
			}
		}
	}
	delete(visited, name)
	result := make([]string, 0, len(visited))
	for found := range visited {
		result = append(result, found)
	}
	slices.Sort(result)
	return result
}
