package main

import (
	"testing"

	"github.com/urfave/cli/v3"
)

func TestMergePullRequestDisablesShallowAndPartialFetch(t *testing.T) {
	plugin := Plugin{Config: Config{
		Depth:            1,
		MergePullRequest: true,
		Partial:          true,
		filter:           "tree:0",
	}}

	SetDefaults(&cli.Command{}, &plugin)

	if plugin.Config.Depth != 0 {
		t.Errorf("Expected full history, got depth %d", plugin.Config.Depth)
	}
	if plugin.Config.Partial {
		t.Error("Expected partial fetching to be disabled")
	}
	if plugin.Config.filter != "" {
		t.Errorf("Expected partial filter to be cleared, got %q", plugin.Config.filter)
	}
}
