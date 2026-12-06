//go:build aifscripted

// This file is in a binary built with the tag aifscripted only, for the
// end-to-end tests: --agent-script makes the assistant answer from a script
// (see internal/agent/agenttest) instead of the Claude API.

package main

import (
	"flag"

	"github.com/skin27/aif/internal/agent"
	"github.com/skin27/aif/internal/agent/agenttest"
)

func init() {
	extraFlags = append(extraFlags, func(flags *flag.FlagSet, opts *options) {
		flags.StringVar(&opts.agentScript, "agent-script", "", "a JSON script the assistant answers from, instead of the Claude API (test builds only)")
	})
	testModel = func(opts options) (agent.Model, error) {
		return agenttest.Load(opts.agentScript)
	}
}
