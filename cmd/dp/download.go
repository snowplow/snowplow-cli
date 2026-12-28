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
	"github.com/snowplow/snowplow-cli/internal/download"
	snplog "github.com/snowplow/snowplow-cli/internal/logging"
	"github.com/snowplow/snowplow-cli/internal/util"
	"github.com/spf13/cobra"
)

var downloadCommand = &cobra.Command{
	Use:   "download {directory ./data-products}",
	Short: "Download all tracking plans, event specs and source apps from Snowplow Console",
	Args:  cobra.MaximumNArgs(1),
	Long: `Downloads the latest versions of all tracking plans, event specs and source apps from Snowplow Console.

If no directory is provided then defaults to 'data-products' in the current directory. Source apps are stored in the nested 'source-apps' directory

With --data-structures the data structures are downloaded too, as 'ds download' does it. An event or entity that uses the downloaded version of a data structure then refers to its file with $ref, and one that uses another version keeps its iglu uri.`,
	Example: `  $ snowplow-cli dp download
  $ snowplow-cli dp download ./my-data-products
  $ snowplow-cli dp download --data-structures ./data-structures`,
	Run: func(cmd *cobra.Command, args []string) {
		apiKeyId, _ := cmd.Flags().GetString("api-key-id")
		apiKeySecret, _ := cmd.Flags().GetString("api-key")
		host, _ := cmd.Flags().GetString("host")
		org, _ := cmd.Flags().GetString("org-id")
		format, _ := cmd.Flags().GetString("output-format")
		plain, _ := cmd.Flags().GetBool("plain")
		versions, _ := cmd.Flags().GetBool("versions")
		dataStructuresFolder, _ := cmd.Flags().GetString("data-structures")

		dataProductsFolder := util.DataProductsFolder

		if len(args) != 0 {
			dataProductsFolder = args[0]
		}

		files := util.Files{DataProductsLocation: dataProductsFolder, SourceAppsLocation: util.SourceAppsFolder, ExtentionPreference: format, ImagesLocation: util.ImagesFolder, DataStructuresLocation: dataStructuresFolder}
		cnx := context.Background()

		c, err := console.NewApiClient(cnx, host, apiKeyId, apiKeySecret, org)
		if err != nil {
			snplog.LogFatal(err)
		}

		err = download.DownloadDataProductsAndRelatedResources(files, cnx, c, plain, versions)
		if err != nil {
			snplog.LogFatal(err)
		}

	},
}

func init() {
	DataProductsCmd.AddCommand(downloadCommand)

	downloadCommand.PersistentFlags().StringP("output-format", "f", "yaml", "Format of the files to read/write. json or yaml are supported")
	downloadCommand.PersistentFlags().Bool("plain", false, "Don't include any comments in yaml files")
	downloadCommand.PersistentFlags().String("data-structures", "", "Directory to also download data structures into, to refer to their files with $ref from the events and entities that use the downloaded version")
	downloadCommand.PersistentFlags().Bool("versions", false, "Write the current version of each event specification. Tracking plans whose local file already declares versions keep them without this flag")
}
