/*
Copyright (c) 2013-present Snowplow Analytics Ltd.
All rights reserved.
This software is made available by Snowplow Analytics, Ltd.,
under the terms of the Snowplow Limited Use License Agreement, Version 1.0
located at https://docs.snowplow.io/limited-use-license-1.0
BY INSTALLING, DOWNLOADING, ACCESSING, USING OR DISTRIBUTING ANY PORTION
OF THE SOFTWARE, YOU AGREE TO THE TERMS OF SUCH LICENSE AGREEMENT.
*/

package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/joho/godotenv"
	"github.com/snowplow/snowplow-cli/internal/auth"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

func build() *cobra.Command {
	var testCmd = &cobra.Command{
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			if err := InitConsoleConfig(cmd); err != nil {
				return err
			}

			return nil
		},
		Run: func(cmd *cobra.Command, args []string) {},
	}

	InitConsoleFlags(testCmd)
	testCmd.PersistentFlags().String("config", "", "")
	testCmd.PersistentFlags().String("env-file", "", "")

	return testCmd
}

func unsetConsoleEnv(t *testing.T) {
	t.Helper()
	for _, name := range []string{"API_KEY_ID", "API_KEY", "ORG_ID", "HOST"} {
		t.Setenv(envNamePrefix+name, "")
		if err := os.Unsetenv(envNamePrefix + name); err != nil {
			t.Fatal(err)
		}
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("AppData", filepath.Join(home, "AppData"))
}

func Test_ConfigFromFile(t *testing.T) {
	defer func(old []string) { os.Args = old }(os.Args)
	unsetConsoleEnv(t)

	os.Args = []string{"xxx", "--config", "../testdata/config/config.yml"}

	testCmd := build()

	err := testCmd.Execute()
	if err != nil {
		t.Fatal(err)
	}

	table := []struct {
		flag string
		want string
	}{
		{"host", "totally a url"},
		{"api-key-id", "00000000-0c00-000b-aa00-000000a00000"},
		{"api-key", "00beb000-0b0c-00ed-b0ad-000b00a00000"},
		{"org-id", "0000a0aa-aaba-0fda-a00e-0e0ab0c00b00"},
	}

	for _, row := range table {
		value, _ := testCmd.Flags().GetString(row.flag)
		if value != row.want {
			t.Errorf("%s got %s want %s", row.flag, value, row.want)
		}
	}
}

func Test_ConfigEnvOveride(t *testing.T) {
	defer func(old []string) { os.Args = old }(os.Args)
	unsetConsoleEnv(t)

	os.Args = []string{"xxx", "--config", "../testdata/config/config.yml"}

	t.Setenv("SNOWPLOW_CONSOLE_HOST", "a real url this time")
	t.Setenv("SNOWPLOW_CONSOLE_API_KEY", "but not a secret")

	testCmd := build()

	err := testCmd.Execute()
	if err != nil {
		t.Fatal(err)
	}

	table := []struct {
		flag string
		want string
	}{
		{"host", "a real url this time"},
		{"api-key-id", "00000000-0c00-000b-aa00-000000a00000"},
		{"api-key", "but not a secret"},
		{"org-id", "0000a0aa-aaba-0fda-a00e-0e0ab0c00b00"},
	}

	for _, row := range table {
		value, _ := testCmd.Flags().GetString(row.flag)
		if value != row.want {
			t.Errorf("%s got '%s' want '%s'", row.flag, value, row.want)
		}
	}
}

func Test_ConfigValidate(t *testing.T) {
	defer func(old []string) { os.Args = old }(os.Args)
	unsetConsoleEnv(t)

	table := [][]string{
		{"xxx", "-a", "something", "-H", "something", "-S", "something", "-o", ""},
		{"xxx", "-a", "something", "-H", "something", "-S", "", "-o", "something"},
		{"xxx", "-a", "something", "-H", "", "-S", "something", "-o", "something"},
		{"xxx", "-a", "", "-H", "something", "-S", "something", "-o", "something"},
	}

	testCmd := build()

	for _, os.Args = range table {
		err := testCmd.Execute()
		if err == nil {
			t.Errorf("should have failed for %v", os.Args)
		}
	}
}

func Test_ConfigFromEnvFile(t *testing.T) {
	defer func(old []string) { os.Args = old }(os.Args)
	unsetConsoleEnv(t)

	envFile := "../testdata/config/test.env"
	os.Args = []string{"xxx", "--env-file", envFile}

	testCmd := build()

	err := testCmd.Execute()
	if err != nil {
		t.Fatal(err)
	}

	table := []struct {
		flag string
		want string
	}{
		{"host", "env-file-host"},
		{"api-key-id", "env-file-api-key-id"},
		{"api-key", "env-file-api-key"},
		{"org-id", "env-file-org-id"},
	}

	for _, row := range table {
		value, _ := testCmd.Flags().GetString(row.flag)
		if value != row.want {
			t.Errorf("%s got %s want %s", row.flag, value, row.want)
		}
	}
}

func Test_ConfigEnvFilePrecedence(t *testing.T) {
	defer func(old []string) { os.Args = old }(os.Args)
	unsetConsoleEnv(t)

	envFile := "../testdata/config/test.env"
	configFile := "../testdata/config/config.yml"
	os.Args = []string{"xxx", "--config", configFile, "--env-file", envFile}

	// Set environment variable to test precedence
	t.Setenv("SNOWPLOW_CONSOLE_HOST", "direct-env-var")

	testCmd := build()

	err := testCmd.Execute()
	if err != nil {
		t.Fatal(err)
	}

	table := []struct {
		flag string
		want string
		desc string
	}{
		{"host", "direct-env-var", "direct env var should override .env file"},
		{"api-key-id", "env-file-api-key-id", ".env file should override yaml config"},
		{"api-key", "env-file-api-key", ".env file should override yaml config"},
		{"org-id", "env-file-org-id", ".env file should override yaml config"},
	}

	for _, row := range table {
		value, _ := testCmd.Flags().GetString(row.flag)
		if value != row.want {
			t.Errorf("%s: got '%s' want '%s' (%s)", row.flag, value, row.want, row.desc)
		}
	}
}

func Test_ConfigEnvFileNotFound(t *testing.T) {
	defer func(old []string) { os.Args = old }(os.Args)

	// Test with non-existent explicit .env file
	os.Args = []string{"xxx", "--env-file", "/nonexistent/path/.env"}

	testCmd := build()

	err := testCmd.Execute()
	if err == nil {
		t.Error("should have failed with non-existent .env file")
	}
}

func Test_ConfigEnvFileDiscovery(t *testing.T) {
	defer func(old []string) { os.Args = old }(os.Args)

	// Clean up any existing environment variables that might interfere
	unsetConsoleEnv(t)

	// Create a temporary .env file in current directory
	tempDir := t.TempDir()
	envFile := filepath.Join(tempDir, ".env")

	err := os.WriteFile(envFile, []byte("SNOWPLOW_CONSOLE_HOST=discovered-host\nSNOWPLOW_CONSOLE_API_KEY_ID=discovered-key-id\nSNOWPLOW_CONSOLE_API_KEY=discovered-key\nSNOWPLOW_CONSOLE_ORG_ID=discovered-org-id"), 0644)
	if err != nil {
		t.Fatal(err)
	}

	// Change to temp directory to test discovery
	t.Chdir(tempDir)

	os.Args = []string{"xxx"}

	testCmd := build()

	err = testCmd.Execute()
	if err != nil {
		t.Fatal(err)
	}

	// Check that values were loaded from discovered .env file
	host, _ := testCmd.Flags().GetString("host")
	if host != "discovered-host" {
		t.Errorf("host got '%s' want 'discovered-host'", host)
	}
}

func Test_SaveConfigMergesExistingFile(t *testing.T) {
	t.Run("SaveConfig with existing file - merge values", func(t *testing.T) {
		tempDir := t.TempDir()
		configDir := filepath.Join(tempDir, ".config", "snowplow")
		configPath := filepath.Join(configDir, "snowplow.yml")

		err := os.MkdirAll(configDir, 0755)
		if err != nil {
			t.Fatal(err)
		}

		existingConfig := map[string]any{
			"console": map[string]any{
				"existing-key": "existing-value",
				"api-key-id":   "old-key-id", // This should be overwritten
			},
			"other-section": map[string]any{
				"other-key": "other-value",
			},
		}

		data, err := yaml.Marshal(existingConfig)
		if err != nil {
			t.Fatal(err)
		}

		err = os.WriteFile(configPath, data, 0644)
		if err != nil {
			t.Fatal(err)
		}

		originalGetConfigPath := getConfigPath
		getConfigPath = func() string {
			return configPath
		}
		defer func() { getConfigPath = originalGetConfigPath }()

		// Test SaveConfig
		err = SaveConfig("test-org-id", "test-api-key-id", "test-api-key", "https://test.example.com")
		if err != nil {
			t.Fatal(err)
		}

		// Read the saved config file
		savedData, err := os.ReadFile(configPath)
		if err != nil {
			t.Fatal(err)
		}

		var savedConfig map[string]any
		err = yaml.Unmarshal(savedData, &savedConfig)
		if err != nil {
			t.Fatal(err)
		}

		consoleConfig, ok := savedConfig["console"].(map[string]any)
		if !ok {
			t.Fatal("console section not found or not a map")
		}

		if consoleConfig["api-key"] != "test-api-key" {
			t.Errorf("api-key got '%v' want 'test-api-key'", consoleConfig["api-key"])
		}
		if consoleConfig["api-key-id"] != "test-api-key-id" {
			t.Errorf("api-key-id got '%v' want 'test-api-key-id'", consoleConfig["api-key-id"])
		}
		if consoleConfig["org-id"] != "test-org-id" {
			t.Errorf("org-id got '%v' want 'test-org-id'", consoleConfig["org-id"])
		}
		if consoleConfig["host"] != "https://test.example.com" {
			t.Errorf("host got '%v' want 'https://test.example.com'", consoleConfig["host"])
		}

		if consoleConfig["existing-key"] != "existing-value" {
			t.Errorf("existing-key got '%v' want 'existing-value'", consoleConfig["existing-key"])
		}

		otherSection, ok := savedConfig["other-section"].(map[string]any)
		if !ok {
			t.Fatal("other-section not found or not a map")
		}
		if otherSection["other-key"] != "other-value" {
			t.Errorf("other-key got '%v' want 'other-value'", otherSection["other-key"])
		}
	})
}

func Test_SaveConfigCreatesNewFile(t *testing.T) {
	t.Run("SaveConfig with non-existent file - create new", func(t *testing.T) {
		tempDir := t.TempDir()
		configDir := filepath.Join(tempDir, ".config", "snowplow")
		configPath := filepath.Join(configDir, "snowplow.yml")

		originalGetConfigPath := getConfigPath
		getConfigPath = func() string {
			return configPath
		}
		defer func() { getConfigPath = originalGetConfigPath }()

		err := SaveConfig("new-org-id", "new-api-key-id", "new-api-key", "https://new.example.com")
		if err != nil {
			t.Fatal(err)
		}

		if _, err := os.Stat(configDir); os.IsNotExist(err) {
			t.Error("config directory was not created")
		}

		savedData, err := os.ReadFile(configPath)
		if err != nil {
			t.Fatal(err)
		}

		var savedConfig map[string]any
		err = yaml.Unmarshal(savedData, &savedConfig)
		if err != nil {
			t.Fatal(err)
		}

		consoleConfig, ok := savedConfig["console"].(map[string]any)
		if !ok {
			t.Fatal("console section not found or not a map")
		}

		if consoleConfig["api-key"] != "new-api-key" {
			t.Errorf("api-key got '%v' want 'new-api-key'", consoleConfig["api-key"])
		}
		if consoleConfig["api-key-id"] != "new-api-key-id" {
			t.Errorf("api-key-id got '%v' want 'new-api-key-id'", consoleConfig["api-key-id"])
		}
		if consoleConfig["org-id"] != "new-org-id" {
			t.Errorf("org-id got '%v' want 'new-org-id'", consoleConfig["org-id"])
		}
		if consoleConfig["host"] != "https://new.example.com" {
			t.Errorf("host got '%v' want 'https://new.example.com'", consoleConfig["host"])
		}
	})
}

func Test_SaveConfigDefaultHost(t *testing.T) {
	t.Run("SaveConfig with default host - no host saved", func(t *testing.T) {
		tempDir := t.TempDir()
		configDir := filepath.Join(tempDir, ".config", "snowplow")
		configPath := filepath.Join(configDir, "snowplow.yml")

		originalGetConfigPath := getConfigPath
		getConfigPath = func() string {
			return configPath
		}
		defer func() { getConfigPath = originalGetConfigPath }()

		err := SaveConfig("org-id", "api-key-id", "api-key", "https://console.snowplowanalytics.com")
		if err != nil {
			t.Fatal(err)
		}

		savedData, err := os.ReadFile(configPath)
		if err != nil {
			t.Fatal(err)
		}

		var savedConfig map[string]any
		err = yaml.Unmarshal(savedData, &savedConfig)
		if err != nil {
			t.Fatal(err)
		}

		consoleConfig, ok := savedConfig["console"].(map[string]any)
		if !ok {
			t.Fatal("console section not found or not a map")
		}

		if _, exists := consoleConfig["host"]; exists {
			t.Error("host should not be saved when it's the default value")
		}

		if consoleConfig["api-key"] != "api-key" {
			t.Errorf("api-key got '%v' want 'api-key'", consoleConfig["api-key"])
		}
		if consoleConfig["api-key-id"] != "api-key-id" {
			t.Errorf("api-key-id got '%v' want 'api-key-id'", consoleConfig["api-key-id"])
		}
		if consoleConfig["org-id"] != "org-id" {
			t.Errorf("org-id got '%v' want 'org-id'", consoleConfig["org-id"])
		}
	})
}

func Test_SaveConfigCorruptedFile(t *testing.T) {
	t.Run("SaveConfig with corrupted existing file - create new", func(t *testing.T) {
		tempDir := t.TempDir()
		configDir := filepath.Join(tempDir, ".config", "snowplow")
		configPath := filepath.Join(configDir, "snowplow.yml")

		err := os.MkdirAll(configDir, 0755)
		if err != nil {
			t.Fatal(err)
		}

		err = os.WriteFile(configPath, []byte("invalid: yaml: content: ["), 0644)
		if err != nil {
			t.Fatal(err)
		}

		originalGetConfigPath := getConfigPath
		getConfigPath = func() string {
			return configPath
		}
		defer func() { getConfigPath = originalGetConfigPath }()

		err = SaveConfig("recovery-org-id", "recovery-api-key-id", "recovery-api-key", "https://recovery.example.com")
		if err != nil {
			t.Fatal(err)
		}

		savedData, err := os.ReadFile(configPath)
		if err != nil {
			t.Fatal(err)
		}

		var savedConfig map[string]any
		err = yaml.Unmarshal(savedData, &savedConfig)
		if err != nil {
			t.Fatal(err)
		}

		consoleConfig, ok := savedConfig["console"].(map[string]any)
		if !ok {
			t.Fatal("console section not found or not a map")
		}

		if consoleConfig["api-key"] != "recovery-api-key" {
			t.Errorf("api-key got '%v' want 'recovery-api-key'", consoleConfig["api-key"])
		}
		if consoleConfig["api-key-id"] != "recovery-api-key-id" {
			t.Errorf("api-key-id got '%v' want 'recovery-api-key-id'", consoleConfig["api-key-id"])
		}
		if consoleConfig["org-id"] != "recovery-org-id" {
			t.Errorf("org-id got '%v' want 'recovery-org-id'", consoleConfig["org-id"])
		}
		if consoleConfig["host"] != "https://recovery.example.com" {
			t.Errorf("host got '%v' want 'https://recovery.example.com'", consoleConfig["host"])
		}
	})
}

func Test_SaveDotenvFileMergesExistingFile(t *testing.T) {
	t.Run("SaveDotenvFile with existing file - merge values", func(t *testing.T) {
		tempDir := t.TempDir()
		dotenvPath := filepath.Join(tempDir, ".env")

		existingContent := `EXISTING_VAR=existing_value
SNOWPLOW_CONSOLE_API_KEY_ID=old_key_id
OTHER_VAR=other_value`
		err := os.WriteFile(dotenvPath, []byte(existingContent), 0644)
		if err != nil {
			t.Fatal(err)
		}

		t.Chdir(tempDir)

		err = SaveDotenvFile("test-org-id", "test-api-key-id", "test-api-key", "https://test.example.com")
		if err != nil {
			t.Fatal(err)
		}

		dotenvContent, err := godotenv.Read(dotenvPath)
		if err != nil {
			t.Fatal(err)
		}

		if dotenvContent["SNOWPLOW_CONSOLE_API_KEY"] != "test-api-key" {
			t.Errorf("SNOWPLOW_CONSOLE_API_KEY got '%v' want 'test-api-key'", dotenvContent["SNOWPLOW_CONSOLE_API_KEY"])
		}
		if dotenvContent["SNOWPLOW_CONSOLE_API_KEY_ID"] != "test-api-key-id" {
			t.Errorf("SNOWPLOW_CONSOLE_API_KEY_ID got '%v' want 'test-api-key-id'", dotenvContent["SNOWPLOW_CONSOLE_API_KEY_ID"])
		}
		if dotenvContent["SNOWPLOW_CONSOLE_ORG_ID"] != "test-org-id" {
			t.Errorf("SNOWPLOW_CONSOLE_ORG_ID got '%v' want 'test-org-id'", dotenvContent["SNOWPLOW_CONSOLE_ORG_ID"])
		}
		if dotenvContent["SNOWPLOW_CONSOLE_HOST"] != "https://test.example.com" {
			t.Errorf("SNOWPLOW_CONSOLE_HOST got '%v' want 'https://test.example.com'", dotenvContent["SNOWPLOW_CONSOLE_HOST"])
		}

		if dotenvContent["EXISTING_VAR"] != "existing_value" {
			t.Errorf("EXISTING_VAR got '%v' want 'existing_value'", dotenvContent["EXISTING_VAR"])
		}
		if dotenvContent["OTHER_VAR"] != "other_value" {
			t.Errorf("OTHER_VAR got '%v' want 'other_value'", dotenvContent["OTHER_VAR"])
		}
	})
}

func Test_SaveDotenvFileCreatesNewFile(t *testing.T) {
	t.Run("SaveDotenvFile with non-existent file - create new", func(t *testing.T) {
		tempDir := t.TempDir()
		dotenvPath := filepath.Join(tempDir, ".env")

		t.Chdir(tempDir)

		err := SaveDotenvFile("new-org-id", "new-api-key-id", "new-api-key", "https://new.example.com")
		if err != nil {
			t.Fatal(err)
		}

		if _, err := os.Stat(dotenvPath); os.IsNotExist(err) {
			t.Error(".env file was not created")
		}

		dotenvContent, err := godotenv.Read(dotenvPath)
		if err != nil {
			t.Fatal(err)
		}

		if dotenvContent["SNOWPLOW_CONSOLE_API_KEY"] != "new-api-key" {
			t.Errorf("SNOWPLOW_CONSOLE_API_KEY got '%v' want 'new-api-key'", dotenvContent["SNOWPLOW_CONSOLE_API_KEY"])
		}
		if dotenvContent["SNOWPLOW_CONSOLE_API_KEY_ID"] != "new-api-key-id" {
			t.Errorf("SNOWPLOW_CONSOLE_API_KEY_ID got '%v' want 'new-api-key-id'", dotenvContent["SNOWPLOW_CONSOLE_API_KEY_ID"])
		}
		if dotenvContent["SNOWPLOW_CONSOLE_ORG_ID"] != "new-org-id" {
			t.Errorf("SNOWPLOW_CONSOLE_ORG_ID got '%v' want 'new-org-id'", dotenvContent["SNOWPLOW_CONSOLE_ORG_ID"])
		}
		if dotenvContent["SNOWPLOW_CONSOLE_HOST"] != "https://new.example.com" {
			t.Errorf("SNOWPLOW_CONSOLE_HOST got '%v' want 'https://new.example.com'", dotenvContent["SNOWPLOW_CONSOLE_HOST"])
		}
	})
}

func Test_SaveDotenvFileDefaultHost(t *testing.T) {
	t.Run("SaveDotenvFile with default host - no host saved", func(t *testing.T) {
		tempDir := t.TempDir()
		dotenvPath := filepath.Join(tempDir, ".env")

		t.Chdir(tempDir)

		err := SaveDotenvFile("org-id", "api-key-id", "api-key", "https://console.snowplowanalytics.com")
		if err != nil {
			t.Fatal(err)
		}

		dotenvContent, err := godotenv.Read(dotenvPath)
		if err != nil {
			t.Fatal(err)
		}

		if _, exists := dotenvContent["SNOWPLOW_CONSOLE_HOST"]; exists {
			t.Error("SNOWPLOW_CONSOLE_HOST should not be saved when it's the default value")
		}

		if dotenvContent["SNOWPLOW_CONSOLE_API_KEY"] != "api-key" {
			t.Errorf("SNOWPLOW_CONSOLE_API_KEY got '%v' want 'api-key'", dotenvContent["SNOWPLOW_CONSOLE_API_KEY"])
		}
		if dotenvContent["SNOWPLOW_CONSOLE_API_KEY_ID"] != "api-key-id" {
			t.Errorf("SNOWPLOW_CONSOLE_API_KEY_ID got '%v' want 'api-key-id'", dotenvContent["SNOWPLOW_CONSOLE_API_KEY_ID"])
		}
		if dotenvContent["SNOWPLOW_CONSOLE_ORG_ID"] != "org-id" {
			t.Errorf("SNOWPLOW_CONSOLE_ORG_ID got '%v' want 'org-id'", dotenvContent["SNOWPLOW_CONSOLE_ORG_ID"])
		}
	})
}

func Test_SaveDotenvFileEmptyValues(t *testing.T) {
	t.Run("SaveDotenvFile with empty values", func(t *testing.T) {
		tempDir := t.TempDir()
		dotenvPath := filepath.Join(tempDir, ".env")

		t.Chdir(tempDir)

		err := SaveDotenvFile("", "", "", "https://console.snowplowanalytics.com")
		if err != nil {
			t.Fatal(err)
		}

		dotenvContent, err := godotenv.Read(dotenvPath)
		if err != nil {
			t.Fatal(err)
		}

		if dotenvContent["SNOWPLOW_CONSOLE_API_KEY"] != "" {
			t.Errorf("SNOWPLOW_CONSOLE_API_KEY got '%v' want ''(empty)", dotenvContent["SNOWPLOW_CONSOLE_API_KEY"])
		}
		if dotenvContent["SNOWPLOW_CONSOLE_API_KEY_ID"] != "" {
			t.Errorf("SNOWPLOW_CONSOLE_API_KEY_ID got '%v' want ''(empty)", dotenvContent["SNOWPLOW_CONSOLE_API_KEY_ID"])
		}
		if dotenvContent["SNOWPLOW_CONSOLE_ORG_ID"] != "" {
			t.Errorf("SNOWPLOW_CONSOLE_ORG_ID got '%v' want ''(empty)", dotenvContent["SNOWPLOW_CONSOLE_ORG_ID"])
		}

		if _, exists := dotenvContent["SNOWPLOW_CONSOLE_HOST"]; exists {
			t.Error("SNOWPLOW_CONSOLE_HOST should not be saved when it's the default value")
		}
	})
}

func useLogin(t *testing.T, login *auth.Login) {
	t.Helper()
	for _, name := range []string{"API_KEY_ID", "API_KEY", "ORG_ID", "HOST"} {
		t.Setenv(envNamePrefix+name, "")
	}
	home := t.TempDir()
	t.Chdir(home)
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("AppData", filepath.Join(home, "AppData"))
	path := filepath.Join(t.TempDir(), "login.json")
	old := auth.Path
	auth.Path = func() string { return path }
	t.Cleanup(func() { auth.Path = old })
	if login != nil {
		if err := auth.Save(login); err != nil {
			t.Fatal(err)
		}
	}
}

func Test_ConfigSavedLoginReplacesApiKey(t *testing.T) {
	defer func(old []string) { os.Args = old }(os.Args)
	useLogin(t, &auth.Login{AccessToken: "token", OrgID: "login-org", Host: "the-host"})

	os.Args = []string{"xxx", "--config", "/nonexistent.yml", "-H", "the-host"}
	testCmd := build()
	if err := testCmd.Execute(); err != nil {
		t.Fatalf("a saved login should be enough to run: %v", err)
	}
	if org, _ := testCmd.Flags().GetString("org-id"); org != "login-org" {
		t.Errorf("org-id got %s want login-org", org)
	}

	os.Args = []string{"xxx", "--config", "/nonexistent.yml", "-H", "the-host", "-o", "other-org"}
	testCmd = build()
	if err := testCmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if org, _ := testCmd.Flags().GetString("org-id"); org != "other-org" {
		t.Errorf("org-id got %s want other-org", org)
	}
}

func Test_ConfigSavedLoginIgnored(t *testing.T) {
	defer func(old []string) { os.Args = old }(os.Args)
	useLogin(t, &auth.Login{AccessToken: "token", OrgID: "login-org", Host: "the-host"})

	table := map[string][]string{
		"login is for another host": {"xxx", "--config", "/nonexistent.yml", "-H", "other-host"},
		"half an api key is given":  {"xxx", "--config", "/nonexistent.yml", "-H", "the-host", "-a", "key-id"},
	}

	for name, args := range table {
		os.Args = args
		if err := build().Execute(); err == nil {
			t.Errorf("should have failed when %s", name)
		}
	}
}

func Test_ConfigApiKeyWinsOverSavedLogin(t *testing.T) {
	defer func(old []string) { os.Args = old }(os.Args)
	useLogin(t, &auth.Login{AccessToken: "token", OrgID: "login-org", Host: "the-host"})

	os.Args = []string{"xxx", "--config", "/nonexistent.yml", "-H", "the-host", "-a", "key-id", "-S", "key"}
	if err := build().Execute(); err == nil {
		t.Error("should have failed: the organization of the login must not be used with an api key")
	}
}

func Test_ConfigUnreadableSavedLogin(t *testing.T) {
	defer func(old []string) { os.Args = old }(os.Args)
	useLogin(t, nil)
	if err := os.WriteFile(auth.Path(), []byte("{not json"), 0600); err != nil {
		t.Fatal(err)
	}

	os.Args = []string{"xxx", "--config", "/nonexistent.yml", "-H", "the-host"}
	err := build().Execute()
	if err == nil || !strings.Contains(err.Error(), "failed to parse login file") {
		t.Errorf("expected the unreadable login file to be reported, got: %v", err)
	}

	os.Args = []string{"xxx", "--config", "/nonexistent.yml", "-H", "the-host", "-a", "id", "-S", "key", "-o", "org"}
	if err := build().Execute(); err != nil {
		t.Errorf("an api key should make the login file irrelevant: %v", err)
	}
}

func Test_ConfigForSetupIgnoresSavedLogin(t *testing.T) {
	useLogin(t, &auth.Login{AccessToken: "token", OrgID: "login-org", Host: "the-host"})

	hostOnly := &cobra.Command{Run: func(cmd *cobra.Command, args []string) {}}
	hostOnly.Flags().String("host", "the-host", "")
	hostOnly.Flags().String("config", "/nonexistent.yml", "")
	hostOnly.Flags().String("env-file", "", "")

	if err := InitConsoleConfigForSetup(hostOnly); err != nil {
		t.Fatalf("a setup command without an org-id flag must not fail on a saved login: %v", err)
	}

	if err := os.WriteFile(auth.Path(), []byte("{not json"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := InitConsoleConfigForSetup(hostOnly); err != nil {
		t.Fatalf("a setup command must not fail on an unreadable login file: %v", err)
	}
}

func Test_ConfigUnparsableValueOrMissingValue(t *testing.T) {
	defer func(old []string) { os.Args = old }(os.Args)
	useLogin(t, nil)
	t.Setenv("SNOWPLOW_CONSOLE_DRY_RUN", "notabool")

	os.Args = []string{"xxx", "--config", "/nonexistent.yml", "-a", "id", "-S", "key", "-o", "org"}
	testCmd := build()
	testCmd.PersistentFlags().Bool("dry-run", false, "")
	err := testCmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "notabool") || !strings.Contains(err.Error(), "dry-run") {
		t.Errorf("expected the unparsable value to be reported, got: %v", err)
	}

	os.Args = []string{"xxx", "--config", "/nonexistent.yml", "-a", "id", "-S", "key"}
	testCmd = build()
	testCmd.PersistentFlags().Bool("dry-run", false, "")
	if err := testCmd.Execute(); err == nil {
		t.Error("expected an error for an unparsable value with a missing value")
	}
}

func Test_ConfigUnparsableFileValueWithEnvReturnsError(t *testing.T) {
	defer func(old []string) { os.Args = old }(os.Args)
	useLogin(t, nil)
	t.Setenv("SNOWPLOW_CONSOLE_DRY_RUN", "")
	t.Setenv("SNOWPLOW_CONSOLE_ORG_ID", "env-org")

	configFile := filepath.Join(t.TempDir(), "snowplow.yml")
	config := "console:\n  api-key-id: id\n  api-key: key\n  dry-run: maybe\n"
	if err := os.WriteFile(configFile, []byte(config), 0600); err != nil {
		t.Fatal(err)
	}

	os.Args = []string{"xxx", "--config", configFile}
	testCmd := build()
	testCmd.PersistentFlags().Bool("dry-run", false, "")
	if err := testCmd.Execute(); err == nil {
		t.Error("expected an error for a config file value that fails to parse")
	}
}

func Test_ConfigUnparsableValueWithSavedLoginReturnsError(t *testing.T) {
	defer func(old []string) { os.Args = old }(os.Args)
	useLogin(t, &auth.Login{AccessToken: "token", OrgID: "login-org", Host: "the-host"})
	t.Setenv("SNOWPLOW_CONSOLE_DRY_RUN", "notabool")

	os.Args = []string{"xxx", "--config", "/nonexistent.yml", "-H", "the-host"}
	testCmd := build()
	testCmd.PersistentFlags().Bool("dry-run", false, "")
	if err := testCmd.Execute(); err == nil {
		t.Error("expected an error for a value that fails to parse")
	}
}

func Test_ConfigForSetupReportsUnparsableValue(t *testing.T) {
	useLogin(t, nil)
	t.Setenv("SNOWPLOW_CONSOLE_DRY_RUN", "notabool")

	setup := &cobra.Command{Run: func(cmd *cobra.Command, args []string) {}}
	setup.Flags().String("host", "the-host", "")
	setup.Flags().String("config", "/nonexistent.yml", "")
	setup.Flags().String("env-file", "", "")
	setup.Flags().Bool("dry-run", false, "")

	err := InitConsoleConfigForSetup(setup)
	if err == nil || !strings.Contains(err.Error(), "notabool") || !strings.Contains(err.Error(), "dry-run") {
		t.Errorf("expected the unparsable value to be reported, got: %v", err)
	}
}

func Test_ConfigInvalidYamlFile(t *testing.T) {
	defer func(old []string) { os.Args = old }(os.Args)
	useLogin(t, nil)

	configFile := filepath.Join(t.TempDir(), "snowplow.yml")
	if err := os.WriteFile(configFile, []byte("console: ["), 0600); err != nil {
		t.Fatal(err)
	}

	os.Args = []string{"xxx", "--config", configFile, "-a", "id", "-S", "key", "-o", "org"}
	if err := build().Execute(); err == nil {
		t.Error("expected an error for an invalid config file")
	}
}

func Test_ApplyConfigPrecedence(t *testing.T) {
	envNames := []string{"API_KEY_ID", "API_KEY", "HOST", "ORG_ID", "DRY_RUN"}
	fileConfig := rawAppConfig{Console: map[string]string{
		"api-key-id": "file-id",
		"api-key":    "file-key",
		"host":       "file-host",
		"org-id":     "file-org",
		"dry-run":    "true",
	}}

	newCmd := func() *cobra.Command {
		cmd := &cobra.Command{}
		cmd.Flags().String("api-key-id", "", "")
		cmd.Flags().String("api-key", "", "")
		cmd.Flags().String("host", "default-host", "")
		cmd.Flags().String("org-id", "", "")
		cmd.Flags().Bool("dry-run", false, "")
		return cmd
	}

	tests := []struct {
		name    string
		env     map[string]string
		flags   map[string]string
		config  rawAppConfig
		want    map[string]string
		wantErr string
	}{
		{
			name:   "explicit flag beats env and file",
			env:    map[string]string{"API_KEY_ID": "env-id", "HOST": "env-host"},
			flags:  map[string]string{"api-key-id": "cli-id"},
			config: fileConfig,
			want:   map[string]string{"api-key-id": "cli-id", "host": "env-host", "api-key": "file-key"},
		},
		{
			name:   "explicit empty flag wins even when set by env and file",
			env:    map[string]string{"API_KEY_ID": "env-id"},
			flags:  map[string]string{"api-key-id": ""},
			config: fileConfig,
			want:   map[string]string{"api-key-id": ""},
		},
		{
			name:   "env beats file",
			env:    map[string]string{"HOST": "env-host"},
			config: fileConfig,
			want:   map[string]string{"host": "env-host", "org-id": "file-org"},
		},
		{
			name:   "file used when no env or flag",
			config: fileConfig,
			want:   map[string]string{"api-key-id": "file-id", "host": "file-host"},
		},
		{
			name: "default kept when no source provides a value",
			want: map[string]string{"host": "default-host", "api-key-id": ""},
		},
		{
			name:   "empty env does not block file fallback",
			env:    map[string]string{"API_KEY_ID": ""},
			config: fileConfig,
			want:   map[string]string{"api-key-id": "file-id"},
		},
		{
			name:    "parse error stops applying later flags",
			env:     map[string]string{"DRY_RUN": "notabool"},
			config:  fileConfig,
			want:    map[string]string{"api-key-id": "file-id", "host": "default-host"},
			wantErr: "notabool",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, name := range envNames {
				t.Setenv(envNamePrefix+name, tt.env[name])
			}
			cmd := newCmd()
			for name, value := range tt.flags {
				if err := cmd.Flags().Set(name, value); err != nil {
					t.Fatal(err)
				}
			}
			err := applyConfig(cmd, tt.config)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("applyConfig error got %v want to contain %q", err, tt.wantErr)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			for name, want := range tt.want {
				got, _ := cmd.Flags().GetString(name)
				if got != want {
					t.Errorf("%s got %q want %q", name, got, want)
				}
			}
		})
	}
}

func Test_ConfigFlagBeatsConfigFile(t *testing.T) {
	defer func(old []string) { os.Args = old }(os.Args)
	useLogin(t, nil)

	configFile := filepath.Join(t.TempDir(), "snowplow.yml")
	config := "console:\n  api-key-id: file-id\n  api-key: file-key\n  org-id: file-org\n"
	if err := os.WriteFile(configFile, []byte(config), 0600); err != nil {
		t.Fatal(err)
	}

	os.Args = []string{"xxx", "--config", configFile, "-a", "cli-id"}
	testCmd := build()
	if err := testCmd.Execute(); err != nil {
		t.Fatal(err)
	}

	table := []struct {
		flag string
		want string
	}{
		{"api-key-id", "cli-id"},
		{"api-key", "file-key"},
		{"org-id", "file-org"},
	}

	for _, row := range table {
		value, _ := testCmd.Flags().GetString(row.flag)
		if value != row.want {
			t.Errorf("%s got %s want %s", row.flag, value, row.want)
		}
	}
}

func Test_missingConfigError(t *testing.T) {
	one := missingConfigError([]string{"org-id"}).Error()
	if !strings.HasPrefix(one, "config value \"org-id\" not set\n") {
		t.Errorf("unexpected error for one missing value: %s", one)
	}

	two := missingConfigError([]string{"org-id", "api-key"}).Error()
	if !strings.HasPrefix(two, "config values not set: org-id, api-key\n") {
		t.Errorf("unexpected error for two missing values: %s", two)
	}
}

func Test_missingConfigError_CanBeToldApart(t *testing.T) {
	var missing *MissingConfigError
	if !errors.As(fmt.Errorf("wrapped: %w", missingConfigError([]string{"org-id"})), &missing) {
		t.Fatal("a missing config error was not recognised")
	}
	if errors.As(errors.New("config value \"org-id\" not set"), &missing) {
		t.Fatal("another error was taken for a missing config error")
	}
}
