package requestchain

import (
	"fmt"
	"strings"
)

// ChainRef is the minimal name/dependency information needed to resolve a
// dependency-first execution order across a flat list of requests. It
// exists so callers that don't share the Desktop app's
// map[string]interface{} request shape (e.g. the CLI's Request struct) can
// reuse the same ordering algorithm without adapting their whole model.
type ChainRef struct {
	Name    string
	Depends string
}

// ErrCircularDependency is returned by ResolveOrder when a @depends cycle
// is detected while expanding one of the seed indices.
type ErrCircularDependency struct {
	Name string
}

func (e *ErrCircularDependency) Error() string {
	return fmt.Sprintf("circular dependency detected in request chain at %q", e.Name)
}

// Dependency is one @depends target. Index is -1 when no request matches.
type Dependency struct {
	Name  string
	Index int
}

// DependenciesOf resolves the @depends targets of refs[idx]. A value matching a
// request name exactly is one target; otherwise it is a comma-separated list.
func DependenciesOf(refs []ChainRef, idx int) []Dependency {
	raw := strings.TrimSpace(refs[idx].Depends)
	if raw == "" {
		return nil
	}
	if i := indexByName(refs, raw); i != -1 {
		return []Dependency{{raw, i}}
	}
	var deps []Dependency
	for _, name := range strings.Split(raw, ",") {
		if name = strings.TrimSpace(name); name != "" {
			deps = append(deps, Dependency{name, indexByName(refs, name)})
		}
	}
	return deps
}

// ResolveOrder expands seeds into a dependency-first order. Each request
// appears once, at the position it is first required. Unknown targets are
// left to the caller (see DependenciesOf).
func ResolveOrder(refs []ChainRef, seeds []int) ([]int, error) {
	order := make([]int, 0, len(refs))
	scheduled := make(map[int]bool, len(refs))
	visiting := make(map[int]bool)

	var visit func(idx int) error
	visit = func(idx int) error {
		if idx < 0 || idx >= len(refs) || scheduled[idx] {
			return nil
		}
		if visiting[idx] {
			return &ErrCircularDependency{Name: refs[idx].Name}
		}
		visiting[idx] = true
		defer delete(visiting, idx)

		for _, dep := range DependenciesOf(refs, idx) {
			if dep.Index == -1 {
				continue
			}
			if err := visit(dep.Index); err != nil {
				return err
			}
		}
		scheduled[idx] = true
		order = append(order, idx)
		return nil
	}

	for _, seed := range seeds {
		if err := visit(seed); err != nil {
			return nil, err
		}
	}
	return order, nil
}

func indexByName(refs []ChainRef, name string) int {
	for i, r := range refs {
		if r.Name == name {
			return i
		}
	}
	return -1
}

// ResponseStoreKey returns the positional response-store key for the
// request at the given zero-based execution position, matching the
// "request1", "request2", ... convention used by Execute's responseStore
// and templating.LookupResponse's
// {{requestN...}} placeholders.
func ResponseStoreKey(position int) string {
	return fmt.Sprintf("request%d", position+1)
}
