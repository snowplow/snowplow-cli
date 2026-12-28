/*
Copyright (c) 2013-present Snowplow Analytics Ltd.
All rights reserved.
This software is made available by Snowplow Analytics, Ltd.,
under the terms of the Snowplow Limited Use License Agreement, Version 1.0
located at https://docs.snowplow.io/limited-use-license-1.0
BY INSTALLING, DOWNLOADING, ACCESSING, USING OR DISTRIBUTING ANY PORTION
OF THE SOFTWARE, YOU AGREE TO THE TERMS OF SUCH LICENSE AGREEMENT.
*/

package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func Test_EventsSandboxStart_ReadsFlagsFromConfigAndRunsSignedOut(t *testing.T) {
	isolateCommandInTest(t, "events", "sandbox", "start")
	t.Setenv("SNOWPLOW_CONSOLE_PORT", "0")

	RootCmd.SetArgs([]string{"events", "sandbox", "start", "--silent"})
	err := RootCmd.Execute()

	if err == nil || !strings.Contains(err.Error(), "port must be between 1 and 65535, got 0") {
		t.Fatalf("the port from the environment was not used: %v", err)
	}
}

func Test_EventsSandboxStart_FailsOnConfigItCannotApply(t *testing.T) {
	isolateCommandInTest(t, "events", "sandbox", "start")
	t.Setenv("SNOWPLOW_CONSOLE_PORT", "not-a-port")

	RootCmd.SetArgs([]string{"events", "sandbox", "start", "--silent"})
	err := RootCmd.Execute()

	if err == nil || !strings.Contains(err.Error(), "not-a-port") {
		t.Fatalf("a port that cannot be applied was ignored: %v", err)
	}
}

func Test_EventsSandboxStart_UsesOutputSettingsFromConfig(t *testing.T) {
	isolateCommandInTest(t, "events", "sandbox", "start")
	t.Setenv("SNOWPLOW_CONSOLE_PORT", "0")
	t.Setenv("SNOWPLOW_CONSOLE_JSON_OUTPUT", "true")
	captured, err := os.Create(filepath.Join(t.TempDir(), "stdout"))
	if err != nil {
		t.Fatal(err)
	}
	stdout := os.Stdout
	os.Stdout = captured
	t.Cleanup(func() { os.Stdout = stdout })

	RootCmd.SetArgs([]string{"events", "sandbox", "start"})
	_ = RootCmd.Execute()

	logged, err := os.ReadFile(captured.Name())
	if err != nil {
		t.Fatal(err)
	}
	first, _, _ := strings.Cut(string(logged), "\n")
	var line struct {
		Msg string `json:"msg"`
	}
	err = json.Unmarshal([]byte(first), &line)
	if err != nil || !strings.HasPrefix(line.Msg, "not signed in to Console") {
		t.Fatalf("the output is not JSON as the environment asked: %q (%v)", first, err)
	}
}
