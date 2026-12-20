package ghx

import "github.com/AdrianMP-02/proy/internal/runner"

// ClassifyFailure expone classifyFailure a los tests externos.
func ClassifyFailure(res runner.Result, owner, repo string) Result {
	return classifyFailure(res, owner, repo)
}
