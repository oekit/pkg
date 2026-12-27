package pagination

// 无进展收手的观测出口（#916）：契约澄清后，Walk / WalkEach 新增可选
// OnNoProgress 回调，让「按无进展收手」至少能被消费方告警——收手走成功路径
// 且返回/流出的可能是半截结果（诚实消费 page、恰好两页逐值相同的服务器
// 与「忽略 page 的伪翻页服务器」在返回值上不可区分）。

import (
	"context"
	"errors"
	"testing"
)

// identicalRow 逐值相同的行（批量导入的同状态行形态）。
type identicalRow struct{ Status, Source string }

// identicalFetcher 诚实消费 page 参数的服务器：total 条逐值相同的记录、
// 每条页 pageSize 条，越界返回空短页。共 ceil(total/pageSize)+1 次 fetch。
func identicalFetcher(total, pageSize int, calls *int) func(context.Context, int) ([]identicalRow, error) {
	return func(_ context.Context, page int) ([]identicalRow, error) {
		if calls != nil {
			*calls++
		}
		start := (page - 1) * pageSize
		if start >= total {
			return nil, nil
		}
		end := start + pageSize
		if end > total {
			end = total
		}
		out := make([]identicalRow, 0, end-start)
		for i := start; i < end; i++ {
			out = append(out, identicalRow{Status: "SYNCED", Source: "batch-import"})
		}
		return out, nil
	}
}

// TestWalkWithOptions_NoProgressHonestIdenticalPages 复现 issue #916：诚实
// 分页服务器返回 200 条逐值相同的记录、pageSize=100——无进展检测在第 2 页
// 命中导致只返回 100 条（可能不完整的半截结果）。行为不变（检测不移除），
// 但 OnNoProgress 必须被恰调一次且页码为 2，消费方据此即可告警。
func TestWalkWithOptions_NoProgressHonestIdenticalPages(t *testing.T) {
	const total, pageSize = 200, 100
	calls := 0
	var seen []int
	got, err := WalkWithOptions(context.Background(), pageSize,
		identicalFetcher(total, pageSize, &calls),
		WalkOptions{OnNoProgress: func(page int) { seen = append(seen, page) }})
	if err != nil {
		t.Fatalf("无进展收手是成功路径，不应报错: %v", err)
	}
	if len(got) != pageSize {
		t.Fatalf("无进展收手返回的是半截结果（首页 100 条）, got %d", len(got))
	}
	if calls != 2 {
		t.Fatalf("无进展在第 2 页判定即收手（不再请求第 3 页空短页）, calls=%d", calls)
	}
	if len(seen) != 1 || seen[0] != 2 {
		t.Fatalf("OnNoProgress 应恰回调一次且页码=2, got %v", seen)
	}

	// 零值 WalkOptions / Walk：行为与旧版逐字节一致（返回半截数据、nil 错误，
	// 无观测出口时无法区分——这正是 #916 的契约冲突点，文档已显式声明）。
	calls2 := 0
	legacy, err := Walk(context.Background(), pageSize, identicalFetcher(total, pageSize, &calls2))
	if err != nil || len(legacy) != pageSize || calls2 != 2 {
		t.Fatalf("Walk 旧行为应保持不变: len=%d err=%v calls=%d", len(legacy), err, calls2)
	}
	gotZero, err := WalkWithOptions(context.Background(), pageSize,
		identicalFetcher(total, pageSize, nil), WalkOptions{})
	if err != nil || len(gotZero) != len(legacy) {
		t.Fatalf("零值 WalkOptions 应与 Walk 一致: len=%d err=%v", len(gotZero), err)
	}
}

// TestWalkWithOptions_NoProgressTable 表驱动：伪翻页（忽略 page 恒返整页）
// 命中观测出口、内容逐页不同的等长页序列不触发回调、错误路径无半截结果。
func TestWalkWithOptions_NoProgressTable(t *testing.T) {
	type row struct{ V int }
	tests := []struct {
		name         string
		pageSize     int
		fetch        func(ctx context.Context, page int) ([]row, error)
		wantItems    int
		wantErr      bool
		wantCalls    int
		wantProgress []int // OnNoProgress 收到的页码序列
	}{
		{
			name:     "伪翻页（忽略 page 恒返同一批整页）",
			pageSize: 3,
			fetch: func(_ context.Context, page int) ([]row, error) {
				return []row{{7}, {8}, {9}}, nil // 恒返同一批
			},
			wantItems:    3,
			wantCalls:    2,
			wantProgress: []int{2},
		},
		{
			name:     "等长页内容逐页不同：不触发无进展",
			pageSize: 2,
			fetch: func(_ context.Context, page int) ([]row, error) {
				if page > 4 {
					return nil, nil
				}
				return []row{{page * 10}, {page*10 + 1}}, nil
			},
			wantItems:    8,
			wantCalls:    5,
			wantProgress: nil,
		},
		{
			name:     "短页收尾（自然结束）：不触发无进展",
			pageSize: 3,
			fetch: func(_ context.Context, page int) ([]row, error) {
				if page == 1 {
					return []row{{1}, {2}, {3}}, nil
				}
				return []row{{4}}, nil // 短页
			},
			wantItems:    4,
			wantCalls:    2,
			wantProgress: nil,
		},
		{
			name:     "fetch 失败：返回错误、无半截结果、不触发无进展",
			pageSize: 2,
			fetch: func(_ context.Context, page int) ([]row, error) {
				if page == 3 {
					return nil, errBoomForTest
				}
				return []row{{page}, {page + 1}}, nil
			},
			wantErr:      true,
			wantCalls:    3,
			wantProgress: nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			calls := 0
			var progress []int
			got, err := WalkWithOptions(context.Background(), tt.pageSize,
				func(ctx context.Context, page int) ([]row, error) {
					calls++
					return tt.fetch(ctx, page)
				},
				WalkOptions{OnNoProgress: func(page int) { progress = append(progress, page) }})
			if tt.wantErr {
				if !errors.Is(err, errBoomForTest) {
					t.Fatalf("want boom 链路, got %v", err)
				}
				if got != nil {
					t.Fatalf("错误路径不得返回半截结果, got %v", got)
				}
			} else {
				if err != nil {
					t.Fatalf("不应报错: %v", err)
				}
				if len(got) != tt.wantItems {
					t.Fatalf("len=%d, want %d", len(got), tt.wantItems)
				}
			}
			if calls != tt.wantCalls {
				t.Fatalf("fetch 次数=%d, want %d", calls, tt.wantCalls)
			}
			if len(progress) != len(tt.wantProgress) {
				t.Fatalf("OnNoProgress=%v, want %v", progress, tt.wantProgress)
			}
			for i := range progress {
				if progress[i] != tt.wantProgress[i] {
					t.Fatalf("OnNoProgress=%v, want %v", progress, tt.wantProgress)
				}
			}
		})
	}
}

// errBoomForTest fetch 失败的共享哨兵（errors.Is 链路判定用）。
var errBoomForTest = errors.New("boom")

// TestWalkEachWithOptions_NoProgressTable 流式形态同口径：观测出口在两种
// 收手形态（诚实同值页 / 伪翻页）都回调；正常序列不回调；零值与 WalkEach 一致。
func TestWalkEachWithOptions_NoProgressTable(t *testing.T) {
	tests := []struct {
		name         string
		budget       int
		fetch        func(ctx context.Context, page int) ([]int, error)
		wantYielded  []int
		wantErr      bool
		wantProgress []int
	}{
		{
			name:   "伪翻页（忽略 page 恒返同一批）",
			budget: 50,
			fetch: func(_ context.Context, _ int) ([]int, error) {
				return []int{101, 102, 103}, nil
			},
			wantYielded:  []int{101, 102, 103},
			wantProgress: []int{2},
		},
		{
			name:   "诚实同值页（两页 100 条逐值相同：第 2 页无进展收手，只流出首页）",
			budget: 50,
			fetch: func(_ context.Context, page int) ([]int, error) {
				if page > 2 {
					return nil, nil
				}
				return make([]int, 100), nil // 两页逐值相同（全 0）
			},
			wantYielded:  make([]int, 100),
			wantProgress: []int{2},
		},
		{
			name:   "等长页内容逐页不同：不触发无进展",
			budget: 50,
			fetch: func(_ context.Context, page int) ([]int, error) {
				if page > 2 {
					return nil, nil
				}
				return []int{page, page}, nil
			},
			wantYielded:  []int{1, 1, 2, 2},
			wantProgress: nil,
		},
		{
			name:   "fetch 失败中止：不触发无进展、错误带页码",
			budget: 10,
			fetch: func(_ context.Context, page int) ([]int, error) {
				if page == 2 {
					return nil, errBoomForTest
				}
				return []int{1}, nil
			},
			wantYielded:  []int{1},
			wantErr:      true,
			wantProgress: nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var yielded []int
			var progress []int
			err := WalkEachWithOptions(context.Background(), tt.budget, tt.fetch, func(v int) bool {
				yielded = append(yielded, v)
				return true
			}, WalkOptions{OnNoProgress: func(page int) { progress = append(progress, page) }})
			if tt.wantErr {
				if !errors.Is(err, errBoomForTest) {
					t.Fatalf("want boom 链路, got %v", err)
				}
			} else if err != nil {
				t.Fatalf("不应报错: %v", err)
			}
			if len(yielded) != len(tt.wantYielded) {
				t.Fatalf("yielded len=%d, want %d", len(yielded), len(tt.wantYielded))
			}
			for i := range yielded {
				if yielded[i] != tt.wantYielded[i] {
					t.Fatalf("yielded[%d]=%d, want %d", i, yielded[i], tt.wantYielded[i])
				}
			}
			if len(progress) != len(tt.wantProgress) {
				t.Fatalf("OnNoProgress=%v, want %v", progress, tt.wantProgress)
			}
			for i := range progress {
				if progress[i] != tt.wantProgress[i] {
					t.Fatalf("OnNoProgress=%v, want %v", progress, tt.wantProgress)
				}
			}
		})
	}
}
