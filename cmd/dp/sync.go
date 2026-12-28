/*
Copyright (c) 2013-present Snowplow Analytics Ltd.
All rights reserved.
This software is made available by Snowplow Analytics, Ltd.,
under the terms of the Snowplow Limited Use License Agreement, Version 1.0
located at https://docs.snowplow.io/limited-use-license-1.0
BY INSTALLING, DOWNLOADING, ACCESSING, USING OR DISTRIBUTING ANY PORTION
OF THE SOFTWARE, YOU AGREE TO THE TERMS OF SUCH LICENSE AGREEMENT.
*/

package dp

import (
	"context"

	"github.com/snowplow/snowplow-cli/internal/console"
	"github.com/snowplow/snowplow-cli/internal/release"
	"github.com/spf13/cobra"
)

var syncCommand = &cobra.Command{
	Use:     "sync {directory ./data-products}",
	Aliases: []string{"publish"},
	Short:   "Sync tracking plans, event specs and source apps to Snowplow Console",
	Long: `Sync tracking plans, event specs and source apps to Snowplow Console.

This command syncs local files with Snowplow Console. Tracking plans, event specs and source apps are created or updated as needed.
Tracking plans and source apps that exist in Snowplow Console are updated in place. Structural changes to event specs (name, event, entities) will instead create a new draft version of the event spec.
Use 'release' to also release event specs, which changes the status in Snowplow Console to "published" and enables event spec inference.

A data structure file that a tracking plan or source app references with $ref has to be in Snowplow Console before the sync. Publish it with 'ds publish dev', or pass --publish-data-structures to publish the referenced files that are missing to your development environment as part of this command.

If no directory is provided then defaults to 'data-products' in the current directory. Source apps are stored in the nested 'source-apps' directory`,
	Example: `  $ snowplow-cli dp sync
  $ snowplow-cli dp sync ./my-data-products`,
	Run: func(cmd *cobra.Command, args []string) {
		runDpWorkflow(cmd, args, console.DEV, func(cnx context.Context, c *console.ApiClient, changes *release.DataProductChangeSet, dryRun bool) error {
			return release.Sync(cnx, c, changes, dryRun, false)
		})
	},
}

func init() {
	DataProductsCmd.AddCommand(syncCommand)
	addCommonDpFlags(syncCommand)
}
