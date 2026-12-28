/*
Copyright (c) 2013-present Snowplow Analytics Ltd.
All rights reserved.
This software is made available by Snowplow Analytics, Ltd.,
under the terms of the Snowplow Limited Use License Agreement, Version 1.0
located at https://docs.snowplow.io/limited-use-license-1.0
BY INSTALLING, DOWNLOADING, ACCESSING, USING OR DISTRIBUTING ANY PORTION
OF THE SOFTWARE, YOU AGREE TO THE TERMS OF SUCH LICENSE AGREEMENT.
*/

package validation

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/snowplow/snowplow-cli/internal/changes"
	"github.com/snowplow/snowplow-cli/internal/console"
	"github.com/snowplow/snowplow-cli/internal/model"
	"github.com/snowplow/snowplow-cli/internal/util"
)

type ReferencedDataStructures struct {
	Target      console.DataStructureEnv
	Publish     bool
	DryRun      bool
	GhOut       bool
	ManagedFrom string
	BasePath    string
}

func (r ReferencedDataStructures) EnsurePublished(ctx context.Context, c *console.ApiClient, localByFile map[string]util.LocalDataStructures) error {
	referenced, err := r.referencedByUri(localByFile)
	if err != nil || len(referenced) == 0 {
		return err
	}

	deployed, err := console.NewSchemaDeployChecker(ctx, c)
	if err != nil {
		return err
	}
	notOnDev, notOnProd, err := r.notPublished(deployed, referenced)
	if err != nil {
		return err
	}
	listing, err := console.GetDataStructureListing(ctx, c)
	if err != nil {
		return err
	}
	err = r.sameAsPublished(referenced, listing)
	if err != nil {
		return err
	}
	if len(notOnDev) == 0 && len(notOnProd) == 0 {
		return nil
	}
	if !r.Publish {
		return r.notPublishedError(notOnDev, notOnProd)
	}

	errs := ValidateLocalDs(dataStructuresByFile(slices.Concat(notOnDev, notOnProd)))
	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	err = r.publishToDev(ctx, c, notOnDev, listing)
	if err != nil {
		return err
	}
	return r.publishToProd(ctx, c, notOnProd)
}

func (r ReferencedDataStructures) referencedByUri(localByFile map[string]util.LocalDataStructures) ([]util.LocalDataStructure, error) {
	byUri := map[string]util.LocalDataStructure{}
	for _, file := range slices.Sorted(maps.Keys(localByFile)) {
		local := localByFile[file]
		for _, path := range slices.Sorted(maps.Keys(local)) {
			ds := local[path]
			first, seen := byUri[ds.Uri]
			if !seen {
				byUri[ds.Uri] = ds
				continue
			}
			same, err := util.SameDataStructure(first.DataStructure, ds.DataStructure)
			if err != nil {
				return nil, err
			}
			if !same {
				return nil, fmt.Errorf("%s and %s are both %s, but they differ", r.relative(first.File), r.relative(ds.File), ds.Uri)
			}
		}
	}
	referenced := []util.LocalDataStructure{}
	for _, uri := range slices.Sorted(maps.Keys(byUri)) {
		referenced = append(referenced, byUri[uri])
	}
	return referenced, nil
}

func (r ReferencedDataStructures) sameAsPublished(referenced []util.LocalDataStructure, listing []console.ListResponse) error {
	compared, err := changes.GetChanges(dataStructuresByFile(referenced), listing, console.DEV)
	if err != nil {
		return err
	}
	if len(compared.ToUpdatePatch) == 0 {
		return nil
	}
	lines := []string{"data structures referenced from tracking plans or source applications differ from the version published under the same number:"}
	files := []string{}
	for _, changed := range compared.ToUpdatePatch {
		files = append(files, r.relative(changed.FileName))
	}
	slices.Sort(files)
	for _, file := range files {
		lines = append(lines, "  "+file)
	}
	lines = append(lines, "raise their version, or publish the change first:", "  snowplow-cli ds publish dev "+strings.Join(files, " "))
	return r.reported(files, lines)
}

func (r ReferencedDataStructures) reported(files []string, lines []string) error {
	if r.GhOut {
		for _, file := range files {
			writeGhAnnotation(ghAnnotationError, file, lines...)
		}
	}
	return errors.New(strings.Join(lines, "\n"))
}

func (r ReferencedDataStructures) notPublished(deployed *console.SchemaDeployCheckProvider, referenced []util.LocalDataStructure) ([]util.LocalDataStructure, []util.LocalDataStructure, error) {
	var notOnDev, notOnProd []util.LocalDataStructure
	for _, ds := range referenced {
		found, _, err := deployed.IsDSDeployed(ds.Uri)
		if err != nil {
			return nil, nil, err
		}
		if !found {
			notOnDev = append(notOnDev, ds)
		}
		if r.Target != console.PROD {
			continue
		}
		onProd, err := deployed.IsDSDeployedToProd(ds.Uri)
		if err != nil {
			return nil, nil, err
		}
		if !onProd {
			notOnProd = append(notOnProd, ds)
		}
	}
	return notOnDev, notOnProd, nil
}

func (r ReferencedDataStructures) notPublishedError(notOnDev []util.LocalDataStructure, notOnProd []util.LocalDataStructure) error {
	lines := []string{"data structures referenced from tracking plans or source applications are not published yet:"}
	inNeither := map[string]bool{}
	for _, ds := range notOnDev {
		inNeither[ds.Uri] = true
		lines = append(lines, fmt.Sprintf("  %s (%s) is not in Snowplow Console", r.relative(ds.File), ds.Uri))
	}
	for _, ds := range notOnProd {
		if !inNeither[ds.Uri] {
			lines = append(lines, fmt.Sprintf("  %s (%s) is not on prod", r.relative(ds.File), ds.Uri))
		}
	}
	lines = append(lines, "publish them first:")
	if len(notOnDev) > 0 {
		lines = append(lines, "  snowplow-cli ds publish dev "+r.relativeFiles(notOnDev))
	}
	if len(notOnProd) > 0 {
		lines = append(lines, "  snowplow-cli ds publish prod "+r.relativeFiles(notOnProd))
	}
	lines = append(lines, "or run this command with --publish-data-structures")
	return r.reported(strings.Fields(r.relativeFiles(slices.Concat(notOnDev, notOnProd))), lines)
}

func (r ReferencedDataStructures) relative(file string) string {
	relative, err := filepath.Rel(r.BasePath, file)
	if err != nil {
		return file
	}
	return relative
}

func (r ReferencedDataStructures) relativeFiles(referenced []util.LocalDataStructure) string {
	files := []string{}
	for _, ds := range referenced {
		files = append(files, r.relative(ds.File))
	}
	return strings.Join(files, " ")
}

func dataStructuresByFile(referenced []util.LocalDataStructure) map[string]model.DataStructure {
	byFile := map[string]model.DataStructure{}
	for _, ds := range referenced {
		byFile[ds.File] = ds.DataStructure
	}
	return byFile
}

func (r ReferencedDataStructures) publishToDev(ctx context.Context, c *console.ApiClient, notOnDev []util.LocalDataStructure, listing []console.ListResponse) error {
	if len(notOnDev) == 0 {
		return nil
	}
	toPublish, err := changes.GetChanges(dataStructuresByFile(notOnDev), listing, console.DEV)
	if err != nil {
		return err
	}
	err = changes.PrintChangeset(ctx, toPublish)
	if err != nil {
		return err
	}

	vr, err := ValidateChanges(ctx, c, toPublish)
	if err != nil {
		return err
	}
	vr.Slog(ctx)
	if r.GhOut {
		vr.GithubAnnotate()
	}
	if !vr.Valid {
		return errors.New(vr.Message)
	}
	if r.DryRun {
		return nil
	}
	return changes.PerformChangesDev(ctx, c, toPublish, r.ManagedFrom)
}

func (r ReferencedDataStructures) publishToProd(ctx context.Context, c *console.ApiClient, notOnProd []util.LocalDataStructure) error {
	if len(notOnProd) == 0 {
		return nil
	}
	listing, err := console.GetDataStructureListing(ctx, c)
	if err != nil {
		return err
	}
	toPublish, err := changes.GetChanges(dataStructuresByFile(notOnProd), listing, console.PROD)
	if err != nil {
		return err
	}
	err = changes.PrintChangeset(ctx, toPublish)
	if err != nil {
		return err
	}
	if r.DryRun {
		return nil
	}
	return changes.PerformChangesProd(ctx, c, toPublish, r.ManagedFrom)
}
