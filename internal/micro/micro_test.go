/*
Copyright (c) 2013-present Snowplow Analytics Ltd.
All rights reserved.
This software is made available by Snowplow Analytics, Ltd.,
under the terms of the Snowplow Limited Use License Agreement, Version 1.0
located at https://docs.snowplow.io/limited-use-license-1.0
BY INSTALLING, DOWNLOADING, ACCESSING, USING OR DISTRIBUTING ANY PORTION
OF THE SOFTWARE, YOU AGREE TO THE TERMS OF SUCH LICENSE AGREEMENT.
*/

package micro

import (
	"strings"
	"testing"
)

func TestRun_RejectsPortsDockerCannotPublish(t *testing.T) {
	for _, port := range []int{-1, 0, 65536} {
		err := Run(t.Context(), Options{Image: DefaultImage, Port: port})
		if err == nil || !strings.Contains(err.Error(), "port must be between 1 and 65535") {
			t.Fatalf("port %d: err=%v", port, err)
		}
	}
}
