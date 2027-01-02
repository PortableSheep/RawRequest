package cli

import (
	"fmt"

	rc "rawrequest/internal/requestchain"
)

// RunSelected runs the requests matching names (case-insensitively; none
// selects all), each preceded by its @depends chain. Every request runs at
// most once and can refer to earlier responses by request name or position.
//
// A request is skipped when something it depends on failed: a transport
// error, a status >= 400 or a failed assertion. Unrelated requests still run.
//
// The error reports a broken chain, such as a cycle. Failures of individual
// requests are reported in their results.
func RunSelected(parsed *ParsedHttpFile, runner *Runner, names []string) ([]ResponseResult, error) {
	var seeds []int
	for _, i := range parsed.findIndexesByName(names) {
		if !parsed.Requests[i].IsMock {
			seeds = append(seeds, i)
		}
	}
	return RunRequests(parsed.Requests, runner, seeds, nil)
}

// RunRequests runs the requests at the seed indices with their dependencies.
// onStep, when set, receives each result as it completes. A request that ran
// because of an @depends on another file arrives with index -1 and its
// Source set.
func RunRequests(requests []Request, runner *Runner, seeds []int, onStep func(index int, result ResponseResult)) ([]ResponseResult, error) {
	if len(seeds) == 0 {
		return nil, nil
	}
	refs := make([]rc.ChainRef, len(requests))
	for i, req := range requests {
		refs[i] = rc.ChainRef{Name: req.Name, Depends: req.Depends}
	}
	order, err := rc.ResolveOrder(refs, seeds)
	if err != nil {
		return nil, err
	}

	responses := make(map[string]map[string]interface{}, len(order)*2)
	failed := make(map[int]bool, len(order))
	results := make([]ResponseResult, 0, len(order))
	for pos, idx := range order {
		req := requests[idx]
		var result ResponseResult
		reason := blockedBy(refs, idx, failed)
		if reason == "" {
			var imported []ResponseResult
			imported, reason = runner.runExternalDependencies(refs, idx, responses)
			results = append(results, imported...)
			if onStep != nil {
				for _, step := range imported {
					onStep(-1, step) // not one of this file's requests
				}
			}
		}
		if reason != "" {
			result = ResponseResult{RequestName: req.Name, Method: req.Method, URL: req.URL, Headers: map[string]string{}, Error: "Skipped: " + reason, Skipped: true}
		} else {
			result = runner.ExecuteRequestWithResponses(req, responses)
			response := map[string]interface{}{"body": string(result.rawBody), "status": result.Status, "headers": result.Headers}
			responses[rc.ResponseStoreKey(pos)] = response
			if req.Name != "" {
				responses[req.Name] = response
			}
		}
		failed[idx] = result.Failed()
		results = append(results, result)
		if onStep != nil {
			onStep(idx, result)
		}
		if result.Cancelled || runner.stopOnFailure && result.Failed() {
			break
		}
	}
	return results, nil
}

// StopOnFailure ends a run at the first request that fails.
func (r *Runner) StopOnFailure(stop bool) { r.stopOnFailure = stop }

func blockedBy(refs []rc.ChainRef, idx int, failed map[int]bool) string {
	for _, dep := range rc.DependenciesOf(refs, idx) {
		if dep.Index < 0 && isExternalRef(dep.Name) {
			continue // another file's request; see runExternalDependencies
		}
		if dep.Index < 0 {
			return fmt.Sprintf("@depends %s does not match any request in this file", dep.Name)
		}
		if failed[dep.Index] {
			return fmt.Sprintf("dependency %q did not succeed", dep.Name)
		}
	}
	return ""
}
