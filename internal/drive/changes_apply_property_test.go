package drive

import (
	"fmt"
	"reflect"
	"testing"
)

// 所有事件序列都与原有逐条实现比较，覆盖重复路径、同名移动、缺失来源和顺序。
func FuzzApplyChangesPreservesSequentialContract(f *testing.F) {
	f.Add([]byte{1, 2, 3, 4, 5, 6, 0, 2, 1, 3})
	f.Add([]byte{6, 6, 6, 6, 0, 0, 0, 0})
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 128 {
			data = data[:128]
		}
		objects := make([]Object, 80)
		for i := range objects {
			objects[i] = obj(fmt.Sprintf("file-%d", i%64), int64(i), int64(i+1))
		}
		original := append([]Object(nil), objects...)
		events := []string{ChangeCreated, ChangeUpdated, ChangeRestored, ChangeDeleted, ChangePurged, ChangeMoved, "future"}
		changes := make([]Change, 0, len(data))
		for i, value := range data {
			change := ch(events[int(value)%len(events)], fmt.Sprintf("file-%d", int(value)%90), int64(i+100))
			change.OldPath = fmt.Sprintf("file-%d", (int(value)+i)%90)
			change.Directory = i%2 == 0
			changes = append(changes, change)
		}
		want := applyChangesSequential(objects, changes)
		got := applyChangesIndexed(objects, changes)
		if !reflect.DeepEqual(got, want) || !reflect.DeepEqual(objects, original) {
			t.Fatalf("合并结果或输入不变量不符\nchanges=%+v\ngot=%+v\nwant=%+v", changes, got, want)
		}
		if len(got) > 0 {
			got[0].Path = "修改输出不应影响输入"
			if !reflect.DeepEqual(objects, original) {
				t.Fatal("新旧快照共享可写底层数组")
			}
		}
	})
}
