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
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/snowplow/snowplow-cli/internal/config"
	"github.com/snowplow/snowplow-cli/internal/console"
	snplog "github.com/snowplow/snowplow-cli/internal/logging"
	"github.com/snowplow/snowplow-cli/internal/micro"
	"github.com/snowplow/snowplow-cli/internal/util"
	"github.com/spf13/cobra"
)

var errConsoleConfig error

var sandboxStartCmd = &cobra.Command{
	Use:   "start",
	Short: "Start a sandbox that receives events and follows your local files",
	Long: `Start Snowplow Micro in Docker and validate the events it receives against the
data structures and tracking plans on disk.

Micro reads the files through this command, so a saved change applies without a restart:
a data structure is used from the next event, an event specification within a second.

A schema that is not on disk comes from the data structures published in Snowplow Console,
then from Iglu Central. An event specification on disk is treated as its newest version,
and older versions come from Console. Console is used when you are signed in with
'snowplow-cli login' or have an API key configured, and is read once at start.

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
	PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
		err := snplog.InitLogging(cmd)
		if err != nil {
			return err
		}
		err = config.InitConsoleConfigForSetup(cmd)
		if err != nil {
			return err
		}
		errConsoleConfig = config.InitConsoleConfig(cmd)
		return snplog.InitLogging(cmd)
	},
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
			Console:        consoleClient(ctx, cmd),
			Dump:           dump,
		})
	},
}

func consoleClient(ctx context.Context, cmd *cobra.Command) *console.ApiClient {
	_, missing := errors.AsType[*config.MissingConfigError](errConsoleConfig)
	if missing {
		slog.Info("not signed in to Console, schemas that are not on disk come from Iglu Central only")
		return nil
	}
	if errConsoleConfig != nil {
		slog.Warn("could not read the Console configuration, schemas that are not on disk come from Iglu Central only", "error", errConsoleConfig)
		return nil
	}

	apiKeyID, _ := cmd.Flags().GetString("api-key-id")
	apiKey, _ := cmd.Flags().GetString("api-key")
	host, _ := cmd.Flags().GetString("host")
	org, _ := cmd.Flags().GetString("org-id")
	signingIn, cancel := context.WithTimeout(ctx, micro.ConsoleTimeout)
	defer cancel()
	client, err := console.NewApiClient(signingIn, host, apiKeyID, apiKey, org)
	if err != nil {
		slog.Warn("could not sign in to Console, schemas that are not on disk come from Iglu Central only", "error", err)
		return nil
	}
	return client
}

func init() {
	config.InitConsoleFlags(sandboxStartCmd)
	_ = sandboxStartCmd.PersistentFlags().MarkHidden("managed-from")
	f := sandboxStartCmd.Flags()
	f.Int("port", 9090, "Local port for the Micro collector and UI")
	f.String("image", micro.DefaultImage, "Snowplow Micro Docker image")
	f.StringArray("data-structures", []string{util.DataStructuresFolder}, "Directory with data structures, can be repeated")
	f.StringArray("data-products", []string{util.DataProductsFolder}, "Directory with tracking plans, can be repeated")
	f.String("dump", "", "Write the received events to a file on exit, in the format of 'events sandbox dump'. Use --dump=FILE to choose the file, an existing one is replaced")
	f.Lookup("dump").NoOptDefVal = "sandbox-events.jsonl"
}
