package traffic

import (
	"reflect"
	"testing"

	"github.com/jinglu99/junction/internal/kernel"
	"github.com/jinglu99/junction/internal/model"
	"github.com/jinglu99/junction/internal/store"
)

var resolve = Resolver([]model.Group{{ID: "gSel", Name: "节点选择"}, {ID: "gHK", Name: "香港"}})

func conn(id string, up, down int64, chains ...string) kernel.ConnTraffic {
	return kernel.ConnTraffic{ID: id, Chains: chains, Upload: up, Download: down}
}

func TestCounterObserve(t *testing.T) {
	type step struct {
		day   string
		conns []kernel.ConnTraffic
	}
	tests := []struct {
		name  string
		steps []step
		want  []store.GroupTraffic
	}{
		{
			name:  "第一次只记读数",
			steps: []step{{"d1", []kernel.ConnTraffic{conn("a", 100, 900, "HK 01", "香港", "节点选择")}}},
			want:  []store.GroupTraffic{},
		},
		{
			name: "嵌套分组每一层都记，合计只记一次",
			steps: []step{
				{"d1", []kernel.ConnTraffic{conn("a", 100, 900, "HK 01", "香港", "节点选择")}},
				{"d1", []kernel.ConnTraffic{conn("a", 110, 1000, "HK 01", "香港", "节点选择")}},
			},
			want: []store.GroupTraffic{
				{Day: "d1", Key: Total, Upload: 10, Download: 100},
				{Day: "d1", Key: "gHK", Name: "香港", Upload: 10, Download: 100},
				{Day: "d1", Key: "gSel", Name: "节点选择", Upload: 10, Download: 100},
			},
		},
		{
			name: "新连接全部计入；没经过分组的记到未经分组；内核自带分组按名称",
			steps: []step{
				{"d1", nil},
				{"d1", []kernel.ConnTraffic{conn("a", 1, 2, "DIRECT"), conn("b", 3, 4, "REJECT"), conn("c", 5, 6, "DIRECT", "GLOBAL"), conn("d", 0, 0, "HK 01", "香港")}},
			},
			want: []store.GroupTraffic{
				{Day: "d1", Key: Ungrouped, Upload: 4, Download: 6},
				{Day: "d1", Key: Total, Upload: 9, Download: 12},
				{Day: "d1", Key: "name:GLOBAL", Name: "GLOBAL", Upload: 5, Download: 6},
			},
		},
		{
			name: "跨天分开记；连接关掉后同 ID 再出现按新连接算；读数变小不记负数",
			steps: []step{
				{"d1", []kernel.ConnTraffic{conn("a", 0, 0, "x", "香港")}},
				{"d1", []kernel.ConnTraffic{conn("a", 1, 1, "x", "香港")}},
				{"d2", []kernel.ConnTraffic{conn("a", 3, 4, "x", "香港")}},
				{"d2", nil},
				{"d2", []kernel.ConnTraffic{conn("a", 2, 0, "x", "香港")}},
				{"d2", []kernel.ConnTraffic{conn("a", 1, 0, "x", "香港")}},
			},
			want: []store.GroupTraffic{
				{Day: "d1", Key: Total, Upload: 1, Download: 1},
				{Day: "d1", Key: "gHK", Name: "香港", Upload: 1, Download: 1},
				{Day: "d2", Key: Total, Upload: 4, Download: 3},
				{Day: "d2", Key: "gHK", Name: "香港", Upload: 4, Download: 3},
			},
		},
		{
			name: "同一分组在链路里出现两次只记一次",
			steps: []step{
				{"d1", nil},
				{"d1", []kernel.ConnTraffic{conn("a", 1, 1, "x", "香港", "香港")}},
			},
			want: []store.GroupTraffic{
				{Day: "d1", Key: Total, Upload: 1, Download: 1},
				{Day: "d1", Key: "gHK", Name: "香港", Upload: 1, Download: 1},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var c Counter
			for _, s := range tt.steps {
				c.Observe(s.day, s.conns, resolve)
			}
			if got := c.Pending(); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Pending = %+v\n期望 %+v", got, tt.want)
			}
		})
	}
}

func TestCounterTakeRestore(t *testing.T) {
	var c Counter
	c.Observe("d1", nil, resolve)
	c.Observe("d1", []kernel.ConnTraffic{conn("a", 1, 2, "x", "香港")}, resolve)
	rows := c.Take()
	if len(rows) != 2 || len(c.Pending()) != 0 {
		t.Fatalf("Take = %+v，之后 Pending = %+v", rows, c.Pending())
	}
	c.Observe("d1", []kernel.ConnTraffic{conn("a", 2, 4, "x", "香港")}, resolve)
	c.Restore(rows)
	c.Restore([]store.GroupTraffic{{Day: "d0", Key: "gSel", Name: "节点选择", Upload: 7}})
	want := []store.GroupTraffic{
		{Day: "d0", Key: "gSel", Name: "节点选择", Upload: 7},
		{Day: "d1", Key: Total, Upload: 2, Download: 4},
		{Day: "d1", Key: "gHK", Name: "香港", Upload: 2, Download: 4},
	}
	if got := c.Take(); !reflect.DeepEqual(got, want) {
		t.Errorf("放回后 = %+v", got)
	}
}

func TestSummarize(t *testing.T) {
	rows := []store.GroupTraffic{
		{Day: "d1", Key: Total, Upload: 10, Download: 100},
		{Day: "d2", Key: Total, Upload: 1, Download: 1},
		{Day: "d1", Key: Ungrouped, Upload: 2, Download: 3},
		{Day: "d1", Key: "gHK", Name: "香港旧名", Upload: 5, Download: 50},
		{Day: "d2", Key: "gHK", Name: "香港", Upload: 1, Download: 1},
		{Day: "d2", Key: "gOld", Name: "旧分组新名", Upload: 1, Download: 1},
		{Day: "d1", Key: "gOld", Name: "旧分组", Upload: 1, Download: 1},
		{Day: "d1", Key: "name:GLOBAL", Name: "GLOBAL", Upload: 1, Download: 1},
		{Day: "d1", Key: "gSel", Name: "节点选择", Upload: 6, Download: 50},
	}
	got := Summarize(rows, map[string]string{"gHK": "香港 HK", "gSel": "节点选择"})
	want := Summary{
		Total:     Usage{Upload: 11, Download: 101},
		Ungrouped: Usage{Upload: 2, Download: 3},
		Groups: []GroupUsage{
			{Key: "gHK", Name: "香港 HK", Usage: Usage{6, 51}},
			{Key: "gSel", Name: "节点选择", Usage: Usage{6, 50}},
			{Key: "gOld", Name: "旧分组新名", Usage: Usage{2, 2}, Removed: true},
			{Key: "name:GLOBAL", Name: "GLOBAL", Usage: Usage{1, 1}},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Summarize = %+v\n期望 %+v", got, want)
	}
	if empty := Summarize(nil, nil); empty.Groups == nil || len(empty.Groups) != 0 {
		t.Errorf("没有记录时 Groups 应为空列表：%+v", empty)
	}
}
