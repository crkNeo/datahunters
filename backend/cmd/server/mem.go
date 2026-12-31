package main

import (
	"log"
	"os"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"time"
)

// setupMemory:主機記憶體不大時,Go 預設會讓垃圾累積到「用量的兩倍」才回收,容易被系統(OOM killer)砍掉。
//   - 沒設 GOMEMLIMIT 時,軟上限設成主機記憶體的 60%(接近時提早回收;不是硬上限,不會因此當掉)
//   - 每 10 分鐘記一行用量,之後若又被砍,看紀錄就知道是慢慢漲上去還是瞬間爆掉
func setupMemory() {
	total := memTotalMB("/proc/meminfo")
	if total > 0 && os.Getenv("GOMEMLIMIT") == "" {
		debug.SetMemoryLimit(total * 60 / 100 << 20)
		log.Printf("記憶體:主機 %d MB,Go 軟上限 %d MB", total, total*60/100)
	}
	go func() {
		for range time.Tick(10 * time.Minute) {
			var m runtime.MemStats
			runtime.ReadMemStats(&m)
			log.Printf("記憶體:使用中 %d MB · 向系統要了 %d MB · goroutine %d",
				m.HeapAlloc>>20, (m.Sys-m.HeapReleased)>>20, runtime.NumGoroutine())
		}
	}()
}

// memTotalMB 讀主機總記憶體(非 Linux / 讀不到回 0)。
func memTotalMB(path string) int64 {
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if f := strings.Fields(line); len(f) >= 2 && f[0] == "MemTotal:" {
			kb, _ := strconv.ParseInt(f[1], 10, 64)
			return kb / 1024
		}
	}
	return 0
}
