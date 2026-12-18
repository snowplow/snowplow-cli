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
	"os"
	"os/signal"
	"syscall"

	"github.com/snowplow/snowplow-cli/internal/micro"
	"github.com/spf13/cobra"
)

var receiveCmd = &cobra.Command{
	Use:   "receive",
	Short: "Receive events in a local Snowplow Micro",
	Long: `Start Snowplow Micro in Docker and log the events it receives.

Micro validates each event against the schemas in Iglu Central. Events that fail validation
are logged with the reason. The Micro UI shows the full events.

Requires Docker. Stop with Ctrl+C.`,
	Example: `  $ snowplow-cli events receive
  $ snowplow-cli events receive --port 9191
  $ snowplow-cli events send --collector localhost:9090 --protocol http --schema iglu:com.example/click/jsonschema/1-0-0 --json '{"label":"buy"}'`,
	Args:         cobra.NoArgs,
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

		ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
		defer stop()

		return micro.Run(ctx, micro.Options{Image: image, Port: port})
	},
}

func init() {
	f := receiveCmd.Flags()
	f.Int("port", 9090, "Local port for the Micro collector and UI")
	f.String("image", micro.DefaultImage, "Snowplow Micro Docker image")
}
