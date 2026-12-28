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
	"fmt"
	"log/slog"
	"os"

	"github.com/snowplow/snowplow-cli/internal/console"
	snplog "github.com/snowplow/snowplow-cli/internal/logging"
	"github.com/snowplow/snowplow-cli/internal/release"
	"github.com/snowplow/snowplow-cli/internal/util"
	"github.com/snowplow/snowplow-cli/internal/validation"
	"github.com/spf13/cobra"
)

type dpAction func(context.Context, *console.ApiClient, *release.DataProductChangeSet, bool) error

func runDpWorkflow(cmd *cobra.Command, args []string, dataStructuresTarget console.DataStructureEnv, action dpAction) {
	apiKeyId, _ := cmd.Flags().GetString("api-key-id")
	apiKeySecret, _ := cmd.Flags().GetString("api-key")
	host, _ := cmd.Flags().GetString("host")
	org, _ := cmd.Flags().GetString("org-id")
	dryRun, _ := cmd.Flags().GetBool("dry-run")
	ghOut, _ := cmd.Flags().GetBool("gh-annotate")
	managedFrom, _ := cmd.Flags().GetString("managed-from")
	concurrentReq, _ := cmd.Flags().GetInt("concurrency")
	publishDataStructures, _ := cmd.Flags().GetBool("publish-data-structures")

	concurrentReq = limitConcurrencyAndLogChange(concurrentReq)
	searchPaths := searchPathsOrDefaultAndLogIt(args)

	basePath, err := os.Getwd()
	if err != nil {
		snplog.LogFatal(err)
	}

	cnx := context.Background()

	files, localByFile, err := validation.ReadResourcesResolvingDataStructureRefs(cnx, searchPaths, basePath, ghOut)
	if err != nil {
		snplog.LogFatal(err)
	}

	c, err := console.NewApiClient(cnx, host, apiKeyId, apiKeySecret, org)
	if err != nil {
		snplog.LogFatal(err)
	}

	changes, err := release.FindChanges(cnx, c, files)
	if err != nil {
		snplog.LogFatal(err)
	}

	release.LockChanged(changes, managedFrom)

	err = validation.Validate(cnx, c, files, localByFile, searchPaths, basePath, ghOut, false, changes.IdToFileName, changes.VersionMismatches, concurrentReq)
	if err != nil {
		snplog.LogFatal(err)
	}

	referenced := validation.ReferencedDataStructures{
		Target:      dataStructuresTarget,
		Publish:     publishDataStructures,
		DryRun:      dryRun,
		GhOut:       ghOut,
		ManagedFrom: managedFrom,
		BasePath:    basePath,
	}
	err = referenced.EnsurePublished(cnx, c, localByFile)
	if err != nil {
		snplog.LogFatal(err)
	}

	err = action(cnx, c, changes, dryRun)
	if err != nil {
		snplog.LogFatal(err)
	}
}

func limitConcurrencyAndLogChange(concurrentReq int) int {
	if concurrentReq > 10 {
		slog.Debug("validation", "msg", "concurrency set to > 10, limited to 10")
		return 10
	}

	if concurrentReq < 1 {
		slog.Debug("validation", "msg", "concurrency set to < 1, increased to 1")
		return 1
	}

	return concurrentReq
}

func searchPathsOrDefaultAndLogIt(args []string) []string {
	if len(args) > 0 {
		return args
	}

	slog.Debug("validation", "msg", fmt.Sprintf("no path provided, using default (./%s)", util.DataProductsFolder))
	return []string{util.DataProductsFolder}
}

func addCommonDpFlags(cmd *cobra.Command) {
	cmd.PersistentFlags().Bool("gh-annotate", false, "Output suitable for github workflow annotation (ignores -s)")
	cmd.PersistentFlags().BoolP("dry-run", "d", false, "Only print planned changes without performing them")
	cmd.PersistentFlags().IntP("concurrency", "c", 3, "The number of validation requests to perform at once (maximum 10)")
	cmd.PersistentFlags().Bool("publish-data-structures", false, "Publish the data structure files that tracking plans and source apps reference with $ref when their version is not in Snowplow Console yet")
}
