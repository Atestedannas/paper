package service

import "testing"

func TestBackgroundPanicRecoverySkipsFailedRound(t *testing.T) {
	// 第一轮 panic 必须被捕获，不能扩散终止进程
	runWithPanicRecovery("TEST_BG", func() {
		panic("simulated background panic")
	})

	// 后续轮次仍须正常执行
	executed := false
	runWithPanicRecovery("TEST_BG", func() {
		executed = true
	})
	if !executed {
		t.Fatalf("expected subsequent round to run after panic recovery")
	}
}
