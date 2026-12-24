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
