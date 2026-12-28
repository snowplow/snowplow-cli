/*
Copyright (c) 2013-present Snowplow Analytics Ltd.
All rights reserved.
This software is made available by Snowplow Analytics, Ltd.,
under the terms of the Snowplow Limited Use License Agreement, Version 1.0
located at https://docs.snowplow.io/limited-use-license-1.0
BY INSTALLING, DOWNLOADING, ACCESSING, USING OR DISTRIBUTING ANY PORTION
OF THE SOFTWARE, YOU AGREE TO THE TERMS OF SUCH LICENSE AGREEMENT.
*/

package util

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	. "github.com/snowplow/snowplow-cli/internal/model"
)

func TestCreatesDataStructuresFolderWithFiles(t *testing.T) {
	extension := "yaml"
	vendor1 := "test.my.vendor"
	name1 := "my-test-ds"
	ds1 := DataStructure{
		Meta: DataStructureMeta{Hidden: true, SchemaType: "entity", CustomData: map[string]string{
			"additionalProp1": "string",
			"additionalProp2": "string",
			"additionalProp3": "string",
		},
		},
		Data: map[string]any{
			"self": map[string]any{
				"vendor":  vendor1,
				"name":    name1,
				"format":  "string",
				"version": "1-2-0",
			},
			"schema": "string"},
	}
	vendor2 := "com.test.vendor"
	name2 := "ds2"
	ds2 := DataStructure{
		Meta: DataStructureMeta{Hidden: true, SchemaType: "entity", CustomData: map[string]string{
			"additionalProp1": "string",
			"additionalProp2": "string",
			"additionalProp3": "string",
		},
		},
		Data: map[string]any{
			"self": map[string]any{
				"vendor":  vendor2,
				"name":    name2,
				"format":  "string",
				"version": "1-0-1",
			},
			"schema": "string"},
	}

	dir := t.TempDir()
	files := Files{DataStructuresLocation: dir, ExtentionPreference: extension}
	written, err := files.CreateDataStructures([]DataStructure{ds1, ds2}, false)

	if err != nil {
		t.Fatalf("CreateDataStructures failed: %s", err)
	}

	writtenNames := map[string]any{}
	for file, ds := range written {
		if _, err := os.Stat(file); err != nil {
			t.Errorf("expected the returned file %s to be written: %s", file, err)
		}
		data, err := ds.ParseData()
		if err != nil {
			t.Fatal(err)
		}
		writtenNames[filepath.Base(file)] = data.Self.Name
	}
	wantNames := map[string]any{name1 + "." + extension: name1, name2 + "." + extension: name2}
	if !reflect.DeepEqual(writtenNames, wantNames) {
		t.Errorf("unexpected written files\nwant: %v\ngot:  %v", wantNames, writtenNames)
	}

	if _, err := os.Stat(dir); os.IsNotExist(err) {
		t.Fatalf("%s does not exists", dir)
	}

	filePath1 := filepath.Join(dir, vendor1, fmt.Sprintf("%s.%s", name1, extension))
	if _, err := os.Stat(filePath1); os.IsNotExist(err) {
		t.Fatalf("%s does not exists", filePath1)
	}

	filePath2 := filepath.Join(dir, vendor2, fmt.Sprintf("%s.%s", name2, extension))
	if _, err := os.Stat(filePath2); os.IsNotExist(err) {
		t.Fatalf("%s does not exists", filePath2)
	}
}

func TestCreatesDataStructuresFolderWithFilesJson(t *testing.T) {
	extension := "json"
	vendor1 := "test.my.vendor"
	name1 := "my-test-ds"
	ds1 := DataStructure{
		Meta: DataStructureMeta{Hidden: true, SchemaType: "entity", CustomData: map[string]string{
			"additionalProp1": "string",
			"additionalProp2": "string",
			"additionalProp3": "string",
		},
		},
		Data: map[string]any{
			"self": map[string]any{
				"vendor":  vendor1,
				"name":    name1,
				"format":  "string",
				"version": "1-2-0",
			},
			"schema": "string"}}
	vendor2 := "com.test.vendor"
	name2 := "ds2"
	ds2 := DataStructure{
		Meta: DataStructureMeta{Hidden: true, SchemaType: "entity", CustomData: map[string]string{
			"additionalProp1": "string",
			"additionalProp2": "string",
			"additionalProp3": "string",
		},
		},
		Data: map[string]any{
			"self": map[string]any{
				"vendor":  vendor2,
				"name":    name2,
				"format":  "string",
				"version": "1-0-1",
			},
			"schema": "string"},
	}

	dir := t.TempDir()
	files := Files{DataStructuresLocation: dir, ExtentionPreference: extension}
	_, err := files.CreateDataStructures([]DataStructure{ds1, ds2}, false)

	if err != nil {
		t.Fatalf("CreateDataStructures failed: %s", err)
	}

	if _, err := os.Stat(dir); os.IsNotExist(err) {
		t.Fatalf("%s does not exists", dir)
	}

	filePath1 := filepath.Join(dir, vendor1, fmt.Sprintf("%s.%s", name1, extension))
	if _, err := os.Stat(filePath1); os.IsNotExist(err) {
		t.Fatalf("%s does not exists", filePath1)
	}

	filePath2 := filepath.Join(dir, vendor2, fmt.Sprintf("%s.%s", name2, extension))
	if _, err := os.Stat(filePath2); os.IsNotExist(err) {
		t.Fatalf("%s does not exists", filePath2)
	}
}

func Test_createUniqueNames_OK(t *testing.T) {
	input1 := []idFileName{
		{Id: "id2", FileName: "NaMe"},
		{Id: "id5", FileName: "hey"},
		{Id: "id1", FileName: "Name"},
		{Id: "id3", FileName: "Test"},
		{Id: "id4", FileName: "🐌Hey"},
	}
	expected1 := []idFileName{
		{Id: "id1", FileName: "name-1"},
		{Id: "id2", FileName: "name-2"},
		{Id: "id3", FileName: "test"},
		{Id: "id4", FileName: "hey-1"},
		{Id: "id5", FileName: "hey-2"},
	}

	res := createUniqueNames(input1)

	sort.Slice(res, func(i, j int) bool {
		return res[i].Id < res[j].Id
	})

	if !reflect.DeepEqual(res, expected1) {
		t.Fatalf("Not expected result, expected: %+v, actual: %+v", expected1, res)
	}
}

func TestCreateDataStructures_CaseInsensitiveConflicts(t *testing.T) {
	extension := "yaml"

	ds1 := DataStructure{
		Meta: DataStructureMeta{Hidden: false, SchemaType: "event", CustomData: map[string]string{}},
		Data: map[string]any{
			"self": map[string]any{
				"vendor":  "com.Example",
				"name":    "Article",
				"format":  "jsonschema",
				"version": "1-0-0",
			},
			"schema": "string",
		},
	}

	ds2 := DataStructure{
		Meta: DataStructureMeta{Hidden: false, SchemaType: "event", CustomData: map[string]string{}},
		Data: map[string]any{
			"self": map[string]any{
				"vendor":  "com.example",
				"name":    "article",
				"format":  "jsonschema",
				"version": "1-0-0",
			},
			"schema": "string",
		},
	}

	ds3 := DataStructure{
		Meta: DataStructureMeta{Hidden: false, SchemaType: "event", CustomData: map[string]string{}},
		Data: map[string]any{
			"self": map[string]any{
				"vendor":  "com.example",
				"name":    "user",
				"format":  "jsonschema",
				"version": "1-0-0",
			},
			"schema": "string",
		},
	}

	dir := t.TempDir()
	files := Files{DataStructuresLocation: dir, ExtentionPreference: extension}
	_, err := files.CreateDataStructures([]DataStructure{ds1, ds2, ds3}, false)

	if err != nil {
		t.Fatalf("CreateDataStructures failed with case-insensitive vendor and schema name conflicts: %s", err)
	}

	vendorDirs := []string{}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("Cannot read data structures directory after creating conflicting case vendors com.Example and com.example: %v", err)
	}

	for _, entry := range entries {
		if entry.IsDir() {
			vendorDirs = append(vendorDirs, entry.Name())
		}
	}

	if len(vendorDirs) != 2 {
		t.Fatalf("Case-insensitive vendor conflicts not resolved properly - expected exactly 2 unique vendor directories for com.Example and com.example, got %d directories: %v", len(vendorDirs), vendorDirs)
	}

	for _, vendorDir := range vendorDirs {
		vendorPath := filepath.Join(dir, vendorDir)
		files, err := os.ReadDir(vendorPath)
		if err != nil {
			t.Fatalf("Cannot read vendor directory %s after resolving case conflicts: %v", vendorDir, err)
		}

		if len(files) == 0 {
			t.Fatalf("Vendor directory %s is empty after creating data structures with case conflicts", vendorDir)
		}

		fileNames := make(map[string]bool)
		for _, file := range files {
			lowerName := strings.ToLower(file.Name())
			if fileNames[lowerName] {
				t.Fatalf("Case-insensitive filename conflict not resolved - found duplicate file %s in vendor directory %s after processing Article and article schemas", file.Name(), vendorDir)
			}
			fileNames[lowerName] = true
		}
	}
}

func TestRespectsNoLsp(t *testing.T) {
	extension := "yaml"
	vendor1 := "test.my.vendor"
	name1 := "my-test-ds"
	ds1 := DataStructure{
		Meta: DataStructureMeta{Hidden: true, SchemaType: "entity", CustomData: map[string]string{
			"additionalProp1": "string",
			"additionalProp2": "string",
			"additionalProp3": "string",
		},
		},
		Data: map[string]any{
			"self": map[string]any{
				"vendor":  vendor1,
				"name":    name1,
				"format":  "string",
				"version": "1-2-0",
			},
			"schema": "string"},
	}

	dir := t.TempDir()
	files := Files{DataStructuresLocation: dir, ExtentionPreference: extension}
	_, err := files.CreateDataStructures([]DataStructure{ds1}, false)

	if err != nil {
		t.Fatalf("CreateDataStructures failed: %s", err)
	}

	if _, err := os.Stat(dir); os.IsNotExist(err) {
		t.Fatalf("%s does not exists", dir)
	}

	filePath1 := filepath.Join(dir, vendor1, fmt.Sprintf("%s.%s", name1, extension))
	if _, err := os.Stat(filePath1); os.IsNotExist(err) {
		t.Fatalf("%s does not exists", filePath1)
	}

	// Read the file contents and check for the LSP schema URL
	fileContent, err := os.ReadFile(filePath1)
	if err != nil {
		t.Fatalf("Failed to read file %s: %v", filePath1, err)
	}

	// Check that the file contains the RepoRawFileURL (which is part of the LSP schema URL)
	if !strings.Contains(string(fileContent), RepoRawFileURL) {
		t.Fatalf("Expected file to contain LSP schema URL with %s, but it didn't", RepoRawFileURL)
	}

	_, err = files.CreateDataStructures([]DataStructure{ds1}, true)

	if err != nil {
		t.Fatalf("CreateDataStructures failed: %s", err)
	}

	fileContent, err = os.ReadFile(filePath1)
	if err != nil {
		t.Fatalf("Failed to read file %s: %v", filePath1, err)
	}

	if strings.Contains(string(fileContent), RepoRawFileURL) {
		t.Fatalf("Expected file to not contain LSP schema URL with %s, but it did", RepoRawFileURL)
	}
}

func TestCreateSourceAppsPathHandling(t *testing.T) {
	testSa := CliResource[SourceAppData]{
		ApiVersion:   "v1",
		ResourceType: "source-application",
		ResourceName: "test-sa-id",
		Data: SourceAppData{
			ResourceName: "test-sa-id",
			Name:         "Test Source App",
			Description:  "Test description",
			Owner:        "test@example.com",
			AppIds:       []string{"test-app"},
			Entities:     &EntitiesDef{Tracked: []SchemaRef{}, Enriched: []SchemaRef{}},
		},
	}

	testSas := []CliResource[SourceAppData]{testSa}

	t.Run("RelativePath", func(t *testing.T) {
		tempDir := t.TempDir()
		relativeDir := "test-data-products"

		files := Files{
			DataProductsLocation: relativeDir,
			SourceAppsLocation:   "source-apps",
			ExtentionPreference:  "yaml",
		}

		t.Chdir(tempDir)

		result, err := files.CreateSourceApps(testSas, false)
		if err != nil {
			t.Fatalf("CreateSourceApps failed with relative path '%s': %v", relativeDir, err)
		}

		if len(result) != 1 {
			t.Fatalf("CreateSourceApps with relative path should return exactly 1 source app, got %d", len(result))
		}

		expectedPath := filepath.Join(tempDir, relativeDir, "source-apps", "test-source-app.yaml")
		if _, err := os.Stat(expectedPath); os.IsNotExist(err) {
			t.Fatalf("CreateSourceApps with relative path '%s' should create file at %s but file does not exist", relativeDir, expectedPath)
		}

		var returnedResource CliResource[SourceAppData]
		for _, resource := range result {
			returnedResource = resource
			break
		}

		if returnedResource.ResourceName != testSa.ResourceName {
			t.Fatalf("CreateSourceApps with relative path should return resource with name '%s', got '%s'", testSa.ResourceName, returnedResource.ResourceName)
		}
	})

	t.Run("AbsolutePath", func(t *testing.T) {
		tempDir := t.TempDir()
		absoluteDir := filepath.Join(tempDir, "abs-data-products")

		files := Files{
			DataProductsLocation: absoluteDir,
			SourceAppsLocation:   "source-apps",
			ExtentionPreference:  "yaml",
		}

		result, err := files.CreateSourceApps(testSas, false)
		if err != nil {
			t.Fatalf("CreateSourceApps failed with absolute path '%s': %v", absoluteDir, err)
		}

		if len(result) != 1 {
			t.Fatalf("CreateSourceApps with absolute path should return exactly 1 source app, got %d", len(result))
		}

		expectedPath := filepath.Join(absoluteDir, "source-apps", "test-source-app.yaml")
		if _, err := os.Stat(expectedPath); os.IsNotExist(err) {
			t.Fatalf("CreateSourceApps with absolute path '%s' should create file at %s but file does not exist", absoluteDir, expectedPath)
		}

		var returnedResource CliResource[SourceAppData]
		for _, resource := range result {
			returnedResource = resource
			break
		}

		if returnedResource.ResourceName != testSa.ResourceName {
			t.Fatalf("CreateSourceApps with absolute path should return resource with name '%s', got '%s'", testSa.ResourceName, returnedResource.ResourceName)
		}
	})
}

func TestCreateSourceAppsPathHandlingImageFolder(t *testing.T) {
	t.Run("ImageFolderHandling", func(t *testing.T) {
		tempDir := t.TempDir()

		relativeFiles := Files{
			DataProductsLocation: "test-dp",
			ImagesLocation:       "images",
		}

		t.Chdir(tempDir)

		imagesDir, err := relativeFiles.CreateImageFolder()
		if err != nil {
			t.Fatalf("CreateImageFolder failed with relative data products path 'test-dp': %v", err)
		}

		if _, err := os.Stat(imagesDir); os.IsNotExist(err) {
			t.Fatalf("CreateImageFolder with relative path should create directory at %s but directory does not exist", imagesDir)
		}

		expectedSuffix := filepath.Join("test-dp", "images")
		if !strings.HasSuffix(imagesDir, expectedSuffix) {
			t.Fatalf("CreateImageFolder with relative path should create directory ending with '%s', got '%s'", expectedSuffix, imagesDir)
		}

		absoluteFiles := Files{
			DataProductsLocation: filepath.Join(tempDir, "abs-dp"),
			ImagesLocation:       "images",
		}

		imagesDir, err = absoluteFiles.CreateImageFolder()
		if err != nil {
			t.Fatalf("CreateImageFolder failed with absolute data products path '%s': %v", absoluteFiles.DataProductsLocation, err)
		}

		if _, err := os.Stat(imagesDir); os.IsNotExist(err) {
			t.Fatalf("CreateImageFolder with absolute path should create directory at %s but directory does not exist", imagesDir)
		}

		expectedSuffix = filepath.Join("abs-dp", "images")
		if !strings.HasSuffix(imagesDir, expectedSuffix) {
			t.Fatalf("CreateImageFolder with absolute path should create directory ending with '%s', got '%s'", expectedSuffix, imagesDir)
		}
	})
}

func TestCreateDataStructures_DotsOnlyVendorStaysInside(t *testing.T) {
	ds := DataStructure{
		Meta: DataStructureMeta{SchemaType: "entity"},
		Data: map[string]any{
			"self": map[string]any{
				"vendor":  "..",
				"name":    "escaped",
				"format":  "jsonschema",
				"version": "1-0-0",
			},
			"schema": "string"},
	}

	parent := t.TempDir()
	dir := filepath.Join(parent, "data-structures")
	files := Files{DataStructuresLocation: dir, ExtentionPreference: "yaml"}

	_, err := files.CreateDataStructures([]DataStructure{ds}, true)
	if err != nil {
		t.Fatalf("CreateDataStructures failed: %s", err)
	}

	inside := filepath.Join(dir, "unnamed", "escaped.yaml")
	if _, err := os.Stat(inside); err != nil {
		t.Fatalf("%s should exist: %s", inside, err)
	}

	outside := filepath.Join(parent, "escaped.yaml")
	if _, err := os.Stat(outside); !os.IsNotExist(err) {
		t.Fatalf("%s should not exist", outside)
	}
}

func TestWriteSerializableToFile_RefusesNameLeavingDir(t *testing.T) {
	parent := t.TempDir()
	dir := filepath.Join(parent, "data-products")
	if err := os.Mkdir(dir, os.ModePerm); err != nil {
		t.Fatal(err)
	}

	_, err := WriteSerializableToFile(map[string]string{"a": "b"}, dir, "../escaped", "yaml", "")
	if err == nil {
		t.Fatal("expected an error for a name that leaves the folder")
	}

	outside := filepath.Join(parent, "escaped.yaml")
	if !strings.Contains(err.Error(), outside) {
		t.Fatalf("error should name %s, got: %s", outside, err)
	}
	if _, err := os.Stat(outside); !os.IsNotExist(err) {
		t.Fatalf("%s should not exist", outside)
	}
}

func TestWriteSerializableToFile_RefusesSymlinkLeavingDir(t *testing.T) {
	parent := t.TempDir()
	dir := filepath.Join(parent, "data-products")
	if err := os.Mkdir(dir, os.ModePerm); err != nil {
		t.Fatal(err)
	}

	target := filepath.Join(parent, "target.yaml")
	if err := os.WriteFile(target, []byte("untouched"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("..", "target.yaml"), filepath.Join(dir, "linked.yaml")); err != nil {
		t.Fatal(err)
	}

	_, err := WriteSerializableToFile(map[string]string{"a": "b"}, dir, "linked", "yaml", "")
	if err == nil {
		t.Fatal("expected an error for a symlink that leaves the folder")
	}

	content, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != "untouched" {
		t.Fatalf("%s should be untouched, got: %s", target, content)
	}
}

func TestCreateDataStructures_RefusesVendorSymlinkLeavingDir(t *testing.T) {
	ds := DataStructure{
		Meta: DataStructureMeta{SchemaType: "entity"},
		Data: map[string]any{
			"self": map[string]any{
				"vendor":  "com.example",
				"name":    "escaped",
				"format":  "jsonschema",
				"version": "1-0-0",
			},
			"schema": "string"},
	}

	parent := t.TempDir()
	dir := filepath.Join(parent, "data-structures")
	outside := filepath.Join(parent, "outside")
	if err := os.Mkdir(dir, os.ModePerm); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(outside, os.ModePerm); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("..", "outside"), filepath.Join(dir, "com.example")); err != nil {
		t.Fatal(err)
	}

	files := Files{DataStructuresLocation: dir, ExtentionPreference: "yaml"}
	_, err := files.CreateDataStructures([]DataStructure{ds}, true)
	if err == nil {
		t.Fatal("expected an error for a vendor folder that leaves the output folder")
	}

	entries, err := os.ReadDir(outside)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("%s should stay empty, got %d entries", outside, len(entries))
	}
}

func Test_mkdirInside(t *testing.T) {
	t.Run("CreatesMissingParentAndFolder", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "data-structures")

		path, err := mkdirInside(dir, "com.example")
		if err != nil {
			t.Fatalf("mkdirInside failed: %s", err)
		}

		expectedPath := filepath.Join(dir, "com.example")
		if path != expectedPath {
			t.Fatalf("expected path %s, got %s", expectedPath, path)
		}
		if info, err := os.Stat(expectedPath); err != nil || !info.IsDir() {
			t.Fatalf("%s should be a folder", expectedPath)
		}
	})

	t.Run("RefusesNameLeavingDir", func(t *testing.T) {
		parent := t.TempDir()
		dir := filepath.Join(parent, "data-structures")

		_, err := mkdirInside(dir, "../escaped")
		if err == nil {
			t.Fatal("expected an error for a name that leaves the folder")
		}

		outside := filepath.Join(parent, "escaped")
		if !strings.Contains(err.Error(), outside) {
			t.Fatalf("error should name %s, got: %s", outside, err)
		}
		if _, err := os.Stat(outside); !os.IsNotExist(err) {
			t.Fatalf("%s should not exist", outside)
		}
	})
}

func TestWriteImage(t *testing.T) {
	image := &Image{Ext: ".png", Data: []byte("image-bytes")}

	t.Run("WritesInsideDir", func(t *testing.T) {
		files := Files{DataProductsLocation: t.TempDir(), ImagesLocation: "images"}
		dir, err := files.CreateImageFolder()
		if err != nil {
			t.Fatalf("CreateImageFolder failed: %s", err)
		}

		relativePath, err := files.WriteImage("trigger", dir, image)
		if err != nil {
			t.Fatalf("WriteImage failed: %s", err)
		}

		expectedRelativePath := "./" + filepath.Join("images", "trigger.png")
		if relativePath != expectedRelativePath {
			t.Fatalf("expected relative path %s, got %s", expectedRelativePath, relativePath)
		}

		written, err := os.ReadFile(filepath.Join(dir, "trigger.png"))
		if err != nil {
			t.Fatalf("image should exist: %s", err)
		}
		if string(written) != "image-bytes" {
			t.Fatalf("unexpected image content: %s", written)
		}
	})

	t.Run("RefusesNameLeavingDir", func(t *testing.T) {
		dataProducts := t.TempDir()
		files := Files{DataProductsLocation: dataProducts, ImagesLocation: "images"}
		dir, err := files.CreateImageFolder()
		if err != nil {
			t.Fatalf("CreateImageFolder failed: %s", err)
		}

		_, err = files.WriteImage("../escaped", dir, image)
		if err == nil {
			t.Fatal("expected an error for a name that leaves the folder")
		}

		outside := filepath.Join(dataProducts, "escaped.png")
		if _, err := os.Stat(outside); !os.IsNotExist(err) {
			t.Fatalf("%s should not exist", outside)
		}
	})
}
