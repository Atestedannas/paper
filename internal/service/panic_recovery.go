package service

import (
	"log"
	"runtime/debug"
)

// runWithPanicRecovery 执行单轮后台任务，捕获 panic 并记录堆栈，避免单次异常拖垮整个进程。
func runWithPanicRecovery(component string, fn func()) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("[%s] panic recovered: %v\n%s", component, r, debug.Stack())
		}
	}()
	fn()
}
