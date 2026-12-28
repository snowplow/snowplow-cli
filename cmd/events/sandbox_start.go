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
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/snowplow/snowplow-cli/internal/micro"
	"github.com/snowplow/snowplow-cli/internal/util"
	"github.com/spf13/cobra"
)

var sandboxStartCmd = &cobra.Command{
	Use:   "start",
	Short: "Start a sandbox that receives events and follows your local files",
	Long: `Start Snowplow Micro in Docker and validate the events it receives against the
data structures and tracking plans on disk.

Micro reads the files through this command, so a saved change applies without a restart:
a data structure is used from the next event, an event specification within a second.
Schemas that are not on disk come from Iglu Central.

Each received event is logged with the event specifications it matches. Events that fail
validation are logged with the reason. To see what is inside the events, use the Micro UI
or 'snowplow-cli events sandbox dump', or write them to a file on exit with --dump.

Requires Docker. Stop with Ctrl+C.`,
	Example: `  $ snowplow-cli events sandbox start
  $ snowplow-cli events sandbox start --port 9191
  $ snowplow-cli events sandbox start --data-structures ./schemas --data-products ./tracking-plans
  $ snowplow-cli events sandbox start --dump
  $ snowplow-cli events sandbox start --dump=my-run.jsonl
  $ snowplow-cli events send --collector localhost:9090 --protocol http --schema iglu:com.example/click/jsonschema/1-0-0 --json '{"label":"buy"}'`,
	Args: func(cmd *cobra.Command, args []string) error {
		if len(args) > 0 && cmd.Flags().Changed("dump") {
			return fmt.Errorf("unexpected argument %q, to choose the dump file use --dump=%s", args[0], args[0])
		}
		return cobra.NoArgs(cmd, args)
	},
	SilenceUsage: true,
	RunE: func(cmd *cobra.Command, args []string) error {
		port, err := cmd.Flags().GetInt("port")
		if err != nil {
			return err
		}
		image, err := cmd.Flags().GetString("image")
		if err != nil {
			return err
		}
		dataStructures, err := cmd.Flags().GetStringArray("data-structures")
		if err != nil {
			return err
		}
		dataProducts, err := cmd.Flags().GetStringArray("data-products")
		if err != nil {
			return err
		}
		dump, err := cmd.Flags().GetString("dump")
		if err != nil {
			return err
		}

		ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
		defer stop()

		return micro.Run(ctx, micro.Options{
			Image:          image,
			Port:           port,
			DataStructures: dataStructures,
			DataProducts:   dataProducts,
			Dump:           dump,
		})
	},
}

func init() {
	f := sandboxStartCmd.Flags()
	f.Int("port", 9090, "Local port for the Micro collector and UI")
	f.String("image", micro.DefaultImage, "Snowplow Micro Docker image")
	f.StringArray("data-structures", []string{util.DataStructuresFolder}, "Directory with data structures, can be repeated")
	f.StringArray("data-products", []string{util.DataProductsFolder}, "Directory with tracking plans, can be repeated")
	f.String("dump", "", "Write the received events to a file on exit, in the format of 'events sandbox dump'. Use --dump=FILE to choose the file, an existing one is replaced")
	f.Lookup("dump").NoOptDefVal = "sandbox-events.jsonl"
}
