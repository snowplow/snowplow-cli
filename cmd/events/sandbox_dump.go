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

import (
	"github.com/snowplow/snowplow-cli/internal/config"
	snplog "github.com/snowplow/snowplow-cli/internal/logging"
	"github.com/snowplow/snowplow-cli/internal/micro"
	"github.com/spf13/cobra"
)

var sandboxDumpCmd = &cobra.Command{
	Use:   "dump",
	Short: "Print the events that a running sandbox has received",
	Long: `Print the events that a sandbox started with 'snowplow-cli events sandbox start' has
received so far, or write them to a file. The sandbox keeps running.

The output has one JSON object per line and event, oldest first. Each has a status:

  valid          the event passed validation
  spec_mismatch  the event is valid, but does not match its event specification
  failed         the event or the request failed validation

By default an event has its time, id, app id, schema, data, entities, matched event
specifications and errors. Use --full to add all other fields of the event that have
a value. A request that the sandbox could not read as an event has only a time and errors,
and --full adds the request.

With --reset, an event that arrives while the others are being written is lost.`,
	Example: `  $ snowplow-cli events sandbox dump
  $ snowplow-cli events sandbox dump --schema com.example/click --app-id web
  $ snowplow-cli events sandbox dump --full --output events.jsonl
  $ snowplow-cli events sandbox dump --reset`,
	Args:         cobra.NoArgs,
	SilenceUsage: true,
	PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
		err := snplog.InitLogging(cmd)
		if err != nil {
			return err
		}
		err = config.InitConsoleConfigForSetup(cmd)
		if err != nil {
			return err
		}
		return snplog.InitLogging(cmd)
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		port, err := cmd.Flags().GetInt("port")
		if err != nil {
			return err
		}
		output, err := cmd.Flags().GetString("output")
		if err != nil {
			return err
		}
		schema, err := cmd.Flags().GetString("schema")
		if err != nil {
			return err
		}
		appID, err := cmd.Flags().GetString("app-id")
		if err != nil {
			return err
		}
		full, err := cmd.Flags().GetBool("full")
		if err != nil {
			return err
		}
		reset, err := cmd.Flags().GetBool("reset")
		if err != nil {
			return err
		}

		return micro.Dump(cmd.Context(), micro.DumpOptions{
			Port:   port,
			Output: output,
			Schema: schema,
			AppID:  appID,
			Full:   full,
			Reset:  reset,
		}, cmd.OutOrStdout())
	},
}

func init() {
	f := sandboxDumpCmd.Flags()
	f.Int("port", 9090, "Local port of the sandbox")
	f.String("output", "", "File to write the events to instead of printing them, an existing file is replaced")
	f.String("schema", "", "Only events whose schema contains this text, for example com.example/click")
	f.String("app-id", "", "Only events with this application ID")
	f.Bool("full", false, "Add all other fields of the event that have a value")
	f.Bool("reset", false, "Remove all events from the sandbox afterwards, also the ones that the filters left out")
}
