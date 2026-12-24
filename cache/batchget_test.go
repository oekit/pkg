package cache

import (
	"context"
	"errors"
	"testing"
	"time"
)

type batchGetInner struct {
	*noPeekInner
	calls int
	out   map[string]*string
	err   error
}

func (b *batchGetInner) MGet(_ context.Context, _ ...string) (map[string]*string, error) {
	b.calls++
	return b.out, b.err
}

type batchGetAndHitInner struct {
	*batchGetInner
	mgetExCalls int
}

func (b *batchGetAndHitInner) MGetEx(_ context.Context, _ ...string) (map[string]BatchEntry[string], error) {
	b.mgetExCalls++
	return map[string]BatchEntry[string]{"nil-value": {Hit: true}}, nil
}

type batchHitOnlyInner struct {
	*noPeekInner
	calls int
	out   map[string]BatchEntry[string]
	err   error
}

func (b *batchHitOnlyInner) MGetEx(_ context.Context, _ ...string) (map[string]BatchEntry[string], error) {
	b.calls++
	return b.out, b.err
}

type peekHitInner struct {
	*noPeekInner
	peekCalls int
	hitCalls  int
}

func (p *peekHitInner) Peek(_ context.Context, key string) (*string, bool, error) {
	p.peekCalls++
	v, ok := p.values[key]
	return v, ok, nil
}

func (p *peekHitInner) GetEx(_ context.Context, _ string) (*string, bool, error) {
	p.hitCalls++
	return ptr("from-hit"), true, nil
}

type errHitInner struct {
	*noPeekInner
	err error
}

func (e *errHitInner) GetEx(_ context.Context, _ string) (*string, bool, error) {
	return nil, false, e.err
}

// BatchGetter 优先于 BatchHitGetter：两者都实现时走 MGet，nil 真值键在场。
func TestMGetExOrMGet_BatchGetterPreferred(t *testing.T) {
	inner := &batchGetAndHitInner{batchGetInner: &batchGetInner{
		noPeekInner: &noPeekInner{values: map[string]*string{}},
		out: map[string]*string{
			"nil-value": nil,
			"value":     ptr("v"),
		},
	}}
	got, err := MGetExOrMGet[string](context.Background(), inner, "nil-value", "value", "missing")
	if err != nil {
		t.Fatalf("MGetExOrMGet: %v", err)
	}
	if v, ok := got["nil-value"]; !ok || v != nil {
		t.Fatalf("nil 真值键必须在场且值为 nil，got (%v, ok=%v)", v, ok)
	}
	if v, ok := got["value"]; !ok || v == nil || *v != "v" {
		t.Fatalf("value = (%v, ok=%v)", v, ok)
	}
	if _, ok := got["missing"]; ok {
		t.Fatalf("缺席键不应在场: %+v", got)
	}
	if inner.calls != 1 || inner.mgetExCalls != 0 {
		t.Fatalf("应优先走 BatchGetter.MGet: mget=%d mgetEx=%d", inner.calls, inner.mgetExCalls)
	}
}

// 仅实现 BatchHitGetter 时走 MGetEx，按 Hit 过滤为键在场 map。
func TestMGetExOrMGet_BatchHitGetter(t *testing.T) {
	inner := &batchHitOnlyInner{
		noPeekInner: &noPeekInner{values: map[string]*string{}},
		out: map[string]BatchEntry[string]{
			"nil-value": {Value: nil, Hit: true},
			"value":     {Value: ptr("v"), Hit: true},
			"missing":   {Value: ptr("bogus"), Hit: false},
		},
	}
	got, err := MGetExOrMGet[string](context.Background(), inner, "nil-value", "value", "missing")
	if err != nil {
		t.Fatalf("MGetExOrMGet: %v", err)
	}
	if v, ok := got["nil-value"]; !ok || v != nil {
		t.Fatalf("nil 真值命中必须在场且值为 nil，got (%v, ok=%v)", v, ok)
	}
	if v, ok := got["value"]; !ok || v == nil || *v != "v" {
		t.Fatalf("value = (%v, ok=%v)", v, ok)
	}
	if _, ok := got["missing"]; ok {
		t.Fatalf("Hit=false 的键不应在场: %+v", got)
	}
	if inner.calls != 1 {
		t.Fatalf("BatchHitGetter.MGetEx 调用次数 = %d, want 1", inner.calls)
	}
}

// 无批量能力时逐键委托 GetExOrGet：PeekGetter 优先于 HitGetter。
func TestMGetExOrMGet_PerKeyPeekPreferred(t *testing.T) {
	inner := &peekHitInner{noPeekInner: &noPeekInner{values: map[string]*string{
		"nil-value": nil,
		"value":     ptr("v"),
	}}}
	got, err := MGetExOrMGet[string](context.Background(), inner, "nil-value", "value", "missing")
	if err != nil {
		t.Fatalf("MGetExOrMGet: %v", err)
	}
	if v, ok := got["nil-value"]; !ok || v != nil {
		t.Fatalf("nil 真值命中必须在场且值为 nil，got (%v, ok=%v)", v, ok)
	}
	if v, ok := got["value"]; !ok || v == nil || *v != "v" {
		t.Fatalf("value = (%v, ok=%v)", v, ok)
	}
	if _, ok := got["missing"]; ok {
		t.Fatalf("缺席键不应在场: %+v", got)
	}
	if inner.peekCalls != 3 || inner.hitCalls != 0 {
		t.Fatalf("应逐键走 PeekGetter：peek=%d hit=%d", inner.peekCalls, inner.hitCalls)
	}
}

func TestMGetExOrMGet_PerKeyHitGetter(t *testing.T) {
	inner := &hitOnlyInner{noPeekInner: &noPeekInner{values: map[string]*string{
		"nil-value": nil,
		"value":     ptr("v"),
	}}}
	got, err := MGetExOrMGet[string](context.Background(), inner, "nil-value", "value", "missing")
	if err != nil {
		t.Fatalf("MGetExOrMGet: %v", err)
	}
	if v, ok := got["nil-value"]; !ok || v != nil {
		t.Fatalf("HitGetter nil 真值命中必须在场，got (%v, ok=%v)", v, ok)
	}
	if v, ok := got["value"]; !ok || v == nil || *v != "v" {
		t.Fatalf("value = (%v, ok=%v)", v, ok)
	}
	if _, ok := got["missing"]; ok {
		t.Fatalf("缺席键不应在场: %+v", got)
	}
}

func TestMGetExOrMGet_PerKeyGetFallback(t *testing.T) {
	inner := &noPeekInner{values: map[string]*string{
		"nil-value": nil,
		"value":     ptr("v"),
	}}
	got, err := MGetExOrMGet[string](context.Background(), inner, "nil-value", "value", "missing")
	if err != nil {
		t.Fatalf("MGetExOrMGet: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("仅 Get 退化时只能识别非 nil 命中，got %+v", got)
	}
	if v, ok := got["value"]; !ok || v == nil || *v != "v" {
		t.Fatalf("value = (%v, ok=%v)", v, ok)
	}
}

func TestMGetExOrMGet_ErrorPropagation(t *testing.T) {
	want := errors.New("boom")
	cases := []struct {
		name  string
		inner Cache[string]
	}{
		{"BatchGetter", &batchGetInner{noPeekInner: &noPeekInner{values: map[string]*string{}}, err: want}},
		{"BatchHitGetter", &batchHitOnlyInner{noPeekInner: &noPeekInner{values: map[string]*string{}}, err: want}},
		{"PerKey", &errHitInner{noPeekInner: &noPeekInner{values: map[string]*string{}}, err: want}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := MGetExOrMGet[string](context.Background(), tc.inner, "k")
			if !errors.Is(err, want) {
				t.Fatalf("err = %v, want %v", err, want)
			}
			if got != nil {
				t.Fatalf("出错时应返回 nil map，got %+v", got)
			}
		})
	}
}

func TestMGetExOrMGet_LocalCacheAndEmptyKeys(t *testing.T) {
	ctx := context.Background()
	c := NewLocalCache(LocalConfig[string]{TTL: time.Minute, NoBackgroundSweep: true})
	t.Cleanup(func() { _ = c.Close(ctx) })
	if err := c.Set(ctx, "value", ptr("v")); err != nil {
		t.Fatalf("Set: %v", err)
	}
	if err := c.Set(ctx, "nil-value", nil); err != nil {
		t.Fatalf("Set(nil): %v", err)
	}
	got, err := MGetExOrMGet(ctx, c, "value", "nil-value", "missing")
	if err != nil {
		t.Fatalf("MGetExOrMGet: %v", err)
	}
	if v, ok := got["nil-value"]; !ok || v != nil {
		t.Fatalf("LocalCache nil 真值命中必须在场，got (%v, ok=%v)", v, ok)
	}
	if v, ok := got["value"]; !ok || v == nil || *v != "v" {
		t.Fatalf("value = (%v, ok=%v)", v, ok)
	}
	if _, ok := got["missing"]; ok {
		t.Fatalf("缺席键不应在场: %+v", got)
	}
	empty, err := MGetExOrMGet(ctx, c)
	if err != nil || len(empty) != 0 {
		t.Fatalf("空键集 = (%v, %v)", empty, err)
	}
}

// SingleFlightCache 的 MGet/MGetEx 复用同一单源：内层仅实现 BatchHitGetter
// 时走批量路径仍保留 nil 真值命中。
func TestSingleFlightCache_MGetUsesBatchHitGetter(t *testing.T) {
	inner := &batchHitOnlyInner{
		noPeekInner: &noPeekInner{values: map[string]*string{}},
		out: map[string]BatchEntry[string]{
			"nil-value": {Value: nil, Hit: true},
			"value":     {Value: ptr("v"), Hit: true},
			"missing":   {Hit: false},
		},
	}
	sf := NewSingleFlightCache[string](inner)
	m, err := sf.MGet(context.Background(), "nil-value", "value", "missing")
	if err != nil {
		t.Fatalf("MGet: %v", err)
	}
	if v, ok := m["nil-value"]; !ok || v != nil {
		t.Fatalf("MGet 应保留 nil 真值键，got (%v, ok=%v)", v, ok)
	}
	if v, ok := m["value"]; !ok || v == nil || *v != "v" {
		t.Fatalf("MGet(value) = (%v, ok=%v)", v, ok)
	}
	if _, ok := m["missing"]; ok {
		t.Fatalf("MGet 不应包含缺席键: %+v", m)
	}
	if inner.calls != 1 {
		t.Fatalf("SingleFlightCache.MGet 应委托内层 MGetEx: calls=%d", inner.calls)
	}

	entries, err := sf.MGetEx(context.Background(), "nil-value", "value", "missing")
	if err != nil {
		t.Fatalf("MGetEx: %v", err)
	}
	if e := entries["nil-value"]; !e.Hit || e.Value != nil {
		t.Fatalf("MGetEx(nil 真值) = %+v, want Hit=true Value=nil", e)
	}
	if e := entries["value"]; !e.Hit || e.Value == nil || *e.Value != "v" {
		t.Fatalf("MGetEx(value) = %+v", e)
	}
	if e := entries["missing"]; e.Hit || e.Value != nil {
		t.Fatalf("MGetEx(missing) = %+v, want Hit=false", e)
	}
}
