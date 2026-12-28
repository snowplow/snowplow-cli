/*
Copyright (c) 2013-present Snowplow Analytics Ltd.
All rights reserved.
This software is made available by Snowplow Analytics, Ltd.,
under the terms of the Snowplow Limited Use License Agreement, Version 1.0
located at https://docs.snowplow.io/limited-use-license-1.0
BY INSTALLING, DOWNLOADING, ACCESSING, USING OR DISTRIBUTING ANY PORTION
OF THE SOFTWARE, YOU AGREE TO THE TERMS OF SUCH LICENSE AGREEMENT.
*/

package events

import "github.com/spf13/cobra"

var sandboxCmd = &cobra.Command{
	Use:     "sandbox",
	Aliases: []string{"micro"},
	Short:   "Test events locally in a sandbox that runs Snowplow Micro",
	Long: `Test events locally in a sandbox that runs Snowplow Micro in Docker.

Snowplow Micro is a small Snowplow pipeline. It receives events, validates them and keeps
them in memory, and never sends them to your real pipeline.`,
	Example: `  $ snowplow-cli events sandbox start
  $ snowplow-cli events sandbox dump`,
}

func init() {
	sandboxCmd.AddCommand(sandboxStartCmd)
	sandboxCmd.AddCommand(sandboxDumpCmd)
}
