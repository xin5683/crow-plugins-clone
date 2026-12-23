package main

import (
	"fmt"
	"os"

	"github.com/adrg/xdg"
	"github.com/urfave/cli/v3"
)

func SetDefaults(c *cli.Command, p *Plugin) {
	p.Config.BranchExplicit = c.IsSet("branch")
	if p.Config.Branch == "" {
		p.Config.Branch = os.Getenv("CI_COMMIT_BRANCH")
	}
	if p.Config.Branch == "" {
		p.Config.Branch = os.Getenv("CI_REPO_DEFAULT_BRANCH")
	}

	if p.Pipeline.Event == "tag" && !c.IsSet("tags") {
		// tags clone not explicit set but pipeline is triggered by a tag
		// auto set tags cloning to true
		p.Config.Tags = true
	}

	if c.IsSet("tags") && c.IsSet("partial") {
		_, _ = fmt.Fprintln(os.Stdout, "WARNING: ignore partial clone as tags are fetched")
	}

	if p.Config.Tags && p.Config.Partial {
		// if tag fetching is enabled per event or setting, disable partial clone
		p.Config.Partial = false
	}

	if p.Config.MergePullRequest {
		p.Config.Depth = 0
		p.Config.Partial = false
		p.Config.filter = ""
	}

	if p.Config.Partial {
		p.Config.Depth = 1
		p.Config.filter = "tree:0"
	}

	if len(p.Config.Home) == 0 {
		// fallback to system home
		p.Config.Home = xdg.Home
	}
}
