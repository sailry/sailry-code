package tasksnode

import (
	"os"
	"testing"

	tasks "github.com/sailry/sailry-code/modules/code/tasks/service"
)

func TestMain(m *testing.M) {
	tasks.SetTestSkipSync(true)
	os.Exit(m.Run())
}
