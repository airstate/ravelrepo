// Package filter selects packages with turbo's --filter syntax:
// "pkg", "pkg..." (with its dependencies), "...pkg" (with its dependents),
// "./path/glob", and a leading "!" to exclude.
package filter

import (
	"slices"
	"strings"

	"github.com/bmatcuk/doublestar/v4"

	"github.com/social-square/ravel/internal/diag"
	"github.com/social-square/ravel/internal/workspace"
)

// Selector is one parsed --filter value.
type Selector struct {
	Raw          string
	Exclude      bool
	Dependents   bool // leading "..."
	Dependencies bool // trailing "..."
	Path         bool // body is a directory glob ("./apps/*")
	Body         string
}

// Parse parses one --filter value.
func Parse(raw string) (Selector, error) {
	selector := Selector{Raw: raw}
	body := strings.TrimSpace(raw)
	body, selector.Exclude = strings.CutPrefix(body, "!")
	body, selector.Dependents = strings.CutPrefix(body, "...")
	body, selector.Dependencies = strings.CutSuffix(body, "...")
	if strings.HasPrefix(body, "^") || strings.HasPrefix(body, "{") || strings.HasPrefix(body, "[") {
		return Selector{}, diag.New(diag.CodeFilterInvalid, "unsupported filter %q", raw).
			WithSuggestion("use pkg, pkg..., ...pkg, ./path/glob, and ! to exclude")
	}
	if pathBody, isPath := strings.CutPrefix(body, "./"); isPath {
		selector.Path = true
		body = strings.TrimSuffix(pathBody, "/")
	}
	if body == "" {
		return Selector{}, diag.New(diag.CodeFilterInvalid, "empty filter %q", raw)
	}
	selector.Body = body
	return selector, nil
}

// Select returns the package names that the filters select, sorted. With no
// positive filter, the start set is every package, so a list of exclusions
// alone still selects everything else.
func Select(ws *workspace.Workspace, filters []string) ([]string, error) {
	selectors := make([]Selector, 0, len(filters))
	for _, raw := range filters {
		selector, err := Parse(raw)
		if err != nil {
			return nil, err
		}
		selectors = append(selectors, selector)
	}
	included := map[string]bool{}
	hasPositive := false
	for _, selector := range selectors {
		if selector.Exclude {
			continue
		}
		hasPositive = true
		names, err := expand(ws, selector)
		if err != nil {
			return nil, err
		}
		for _, name := range names {
			included[name] = true
		}
	}
	if !hasPositive {
		for _, name := range ws.Names() {
			included[name] = true
		}
	}
	for _, selector := range selectors {
		if !selector.Exclude {
			continue
		}
		names, err := expand(ws, selector)
		if err != nil {
			return nil, err
		}
		for _, name := range names {
			delete(included, name)
		}
	}
	result := make([]string, 0, len(included))
	for name := range included {
		result = append(result, name)
	}
	slices.Sort(result)
	return result, nil
}

func expand(ws *workspace.Workspace, selector Selector) ([]string, error) {
	matched, err := match(ws, selector)
	if err != nil {
		return nil, err
	}
	set := map[string]bool{}
	for _, name := range matched {
		set[name] = true
		if selector.Dependencies {
			for _, dep := range ws.Dependencies(name) {
				set[dep] = true
			}
		}
		if selector.Dependents {
			for _, dependent := range ws.Dependents(name) {
				set[dependent] = true
			}
		}
	}
	names := make([]string, 0, len(set))
	for name := range set {
		names = append(names, name)
	}
	return names, nil
}

func match(ws *workspace.Workspace, selector Selector) ([]string, error) {
	isGlob := strings.ContainsAny(selector.Body, "*?[{")
	matched := []string{}
	for _, pkg := range ws.Packages {
		subject := pkg.Name
		if selector.Path {
			subject = pkg.Dir
		}
		ok := subject == selector.Body
		if isGlob {
			ok, _ = doublestar.Match(selector.Body, subject)
		}
		if ok {
			matched = append(matched, pkg.Name)
		}
	}
	if len(matched) == 0 && !isGlob && !selector.Path {
		return nil, diag.New(diag.CodeFilterNoMatch, "no package named %q", selector.Body).
			WithSuggestion("%s", noMatchHint(ws, selector.Body))
	}
	return matched, nil
}

func noMatchHint(ws *workspace.Workspace, name string) string {
	if suggestion := diag.DidYouMean(name, ws.Names()); suggestion != "" {
		return suggestion
	}
	return "rav ls lists every package"
}
