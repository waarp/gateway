package testhelpers

import (
	"os"
	"testing"

	"github.com/smartystreets/goconvey/convey"

	"code.waarp.fr/apps/gateway/gateway/pkg/logging/log"
	"code.waarp.fr/apps/gateway/gateway/pkg/logging/logtest"
)

func TestLogger(c convey.C, name string) *log.Logger {
	level := log.LevelDebug

	if envLvl := os.Getenv("WAARP_TEST_LOG_LEVEL"); envLvl != "" {
		var err error
		level, err = log.LevelByName(envLvl)
		c.So(err, convey.ShouldBeNil)
	}

	back, err := log.NewBackend(level, log.Stdout, "", "")
	c.So(err, convey.ShouldBeNil)

	return back.NewLogger(name)
}

func TestLoggerWithLevel(c convey.C, name string, level log.Level) *log.Logger {
	back, err := log.NewBackend(level, log.Stdout, "", "")
	c.So(err, convey.ShouldBeNil)

	return back.NewLogger(name)
}

// Deprecated: Use logtest.GetTestLogger instead.
func GetTestLogger(tb testing.TB) *log.Logger {
	tb.Helper()

	return logtest.GetTestLogger(tb)
}

// Deprecated: Use logtest.GetTestLogger instead.
func GetTestLoggerWithLevel(tb testing.TB, level log.Level) *log.Logger {
	tb.Helper()

	return logtest.GetTestLogger(tb, logtest.WithLevel(level.Name()))
}
