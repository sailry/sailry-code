package codedesktop_test

import (
	"os"
	"testing"

	tasks "github.com/sailry/sailry-code/modules/code/tasks/service"
	"github.com/sailry/sailry-harness/sdk/sdktest"
)

func TestMain(m *testing.M) {
	tasks.SetTestSkipSync(true)
	sdktest.EnableFastTestSync()
	os.Exit(m.Run())
}
