package task

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func BenchmarkLANProgressSnapshot(b *testing.B) {
	for _, n := range []int{100, 1000, 10000} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			s := NewStore()
			s.persistPath = filepath.Join(b.TempDir(), "history.json")
			for i := 0; i < n; i++ {
				id := fmt.Sprint(i)
				s.tasks[id] = Task{ID: id, Kind: KindLANSend, Status: StatusRunning, TotalBytes: 1 << 60, CreatedAt: time.Now()}
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if _, err := s.Update("0", func(v *Task) error { v.TransferredBytes++; return nil }); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkLANMemoryProgress(b *testing.B) {
	for _, n := range []int{100, 10000} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			s := NewStore()
			for i := 0; i < n; i++ {
				id := fmt.Sprint(i)
				s.tasks[id] = Task{ID: id, Status: StatusRunning, TotalBytes: 1 << 60}
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if _, err := s.Update("0", func(v *Task) error { v.TransferredBytes++; return nil }); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
