package drive

import (
	"fmt"
	"testing"
)

// 同一输入分别在改动前后运行；不把耗时阈值放进功能测试。
func BenchmarkApplyChanges(b *testing.B) {
	benchmarkChanges(b, ApplyChanges)
}

// 在同一二进制中保留原逐条算法作对照，避免不同机器/负载的时间混比。
func BenchmarkApplyChangesSequential(b *testing.B) {
	benchmarkChanges(b, applyChangesSequential)
}

func benchmarkChanges(b *testing.B, apply func([]Object, []Change) []Object) {
	for _, count := range []int{100, 1000, 10000} {
		objects := make([]Object, count)
		for i := range objects {
			objects[i] = Object{Path: fmt.Sprintf("dir/file-%06d.txt", i), Size: int64(i + 1), FileId: FlexInt64(i + 1)}
		}
		for _, eventCount := range []int{1, count / 10} {
			changes := make([]Change, eventCount)
			for i := range changes {
				changes[i] = Change{Path: objects[i].Path, FileId: objects[i].FileId, Event: ChangeDeleted}
				if i%3 == 1 {
					changes[i].Event = ChangeMoved
					changes[i].OldPath = objects[i].Path
					changes[i].Path = fmt.Sprintf("moved/file-%06d.txt", i)
				}
				if i%3 == 2 {
					changes[i].Event = ChangeCreated
					changes[i].Path = fmt.Sprintf("new/file-%06d.txt", i)
				}
			}
			b.Run(fmt.Sprintf("files=%d/events=%d", count, eventCount), func(b *testing.B) {
				b.ReportAllocs()
				b.ResetTimer()
				for b.Loop() {
					out := apply(objects, changes)
					if len(out) == 0 {
						b.Fatal("合并不应丢掉全部文件")
					}
				}
			})
		}
	}
}
