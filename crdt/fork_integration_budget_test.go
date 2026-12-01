package crdt

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/reearth/ygo/encoding"
)

// Both preflight and producer scheduling are new traversal/allocation paths.
// The server boundary must preserve refusal identity at every reservation.
func TestUnit_ForkIntegrationPendingBudgets(t *testing.T) {
	raw := pendingReverseChain(1, 64)
	sentinel := errors.New("shared server capacity exhausted")
	for _, cap := range []int{16, 100} {
		t.Run(fmt.Sprint(cap), func(t *testing.T) {
			run := func(b *ProcessingBudget) error {
				d := New(WithMaxPendingItems(cap))
				defer d.Destroy()
				err := ApplyUpdateV1WithBudget(d, raw, nil, b)
				if err == nil && (d.GetText("text").Len() != 64 || d.PendingStats().Items != 0) {
					t.Fatal("budgeted complete chain did not restore")
				}
				return err
			}
			total := 0
			if err := run(&ProcessingBudget{Reserve: func(uint64) error { total++; return nil }}); err != nil {
				t.Fatal(err)
			}
			for fail := 1; fail <= total; fail++ {
				calls := 0
				err := run(&ProcessingBudget{Reserve: func(uint64) error {
					calls++
					if calls == fail {
						return sentinel
					}
					return nil
				}})
				if !errors.Is(err, sentinel) {
					t.Fatalf("reservation %d/%d: %v", fail, total, err)
				}
			}
			for _, limit := range []uint64{1, 100, 1000} {
				if err := run(&ProcessingBudget{MaxWork: limit}); !errors.Is(err, ErrProcessingBudgetExceeded) {
					t.Fatalf("work limit %d: %v", limit, err)
				}
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			calls := 0
			err := run(&ProcessingBudget{Context: ctx, Reserve: func(uint64) error {
				calls++
				if calls == total/2 {
					cancel()
				}
				return nil
			}})
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("cancellation: %v", err)
			}
		})
	}
}

// The previous deployed fork (d0f5178) wrote client groups in ascending
// order. This two-client checkpoint contains a text deletion and a map value.
func TestUnit_ForkIntegrationLegacyCheckpoint(t *testing.T) {
	snapshot, err := hex.DecodeString("020301000401017401618101000184010101630102002801016d0176017601016b77036f6c640101010101")
	if err != nil {
		t.Fatal(err)
	}
	d := New()
	defer d.Destroy()
	if err := ApplyUpdateV1WithBudget(d, snapshot, nil, &ProcessingBudget{CompactObjects: true}); err != nil {
		t.Fatal(err)
	}
	obj, ok := d.GetMap("m").Get("v")
	compact, isCompact := obj.(*encoding.Object)
	if !ok || !isCompact || compact.Len() != 1 {
		t.Fatalf("map: %#v", obj)
	}
	k, v := compact.Field(0)
	if k != "k" || v != "old" || d.GetText("t").ToString() != "ac" || d.StateVector().Clock(1) != 3 || d.StateVector().Clock(2) != 1 {
		t.Fatal("legacy checkpoint did not restore")
	}
	state, err := EncodeStateAsUpdateV1WithBudget(d, nil, nil)
	if err != nil || !bytes.Equal(state, EncodeStateAsUpdateV1(d, nil)) {
		t.Fatalf("checkpoint re-encode: %v", err)
	}
	if err := CompareStateAsUpdateV1WithBudget(d, nil, state, nil); err != nil {
		t.Fatal(err)
	}
	vector, err := EncodeStateVectorV1WithBudget(d, nil)
	if err != nil || !bytes.Equal(vector, EncodeStateVectorV1(d)) {
		t.Fatalf("state vector: %v", err)
	}
}

func TestUnit_ForkIntegrationRemoteTextCleanup(t *testing.T) {
	a, b := newTestDoc(1), newTestDoc(2)
	defer a.Destroy()
	defer b.Destroy()
	at, bt := a.GetText("t"), b.GetText("t")
	a.Transact(func(tx *Transaction) { at.Insert(tx, 0, "abc", nil) })
	syncText(t, a, b, nil)
	b.Transact(func(tx *Transaction) { bt.Format(tx, 2, 1, Attributes{"bold": true}) })
	base := EncodeStateAsUpdateV1(b, nil)
	a.Transact(func(tx *Transaction) { at.Delete(tx, 0, 3) })
	deletion := EncodeStateAsUpdateV1(a, b.StateVector())
	syncText(t, a, b, nil)
	want := EncodeStateAsUpdateV1(b, nil)
	run := func(budget *ProcessingBudget) error {
		d := newTestDoc(3)
		defer d.Destroy()
		d.GetText("t")
		if err := ApplyUpdateV1WithBudget(d, base, nil, nil); err != nil {
			t.Fatal(err)
		}
		if err := ApplyUpdateV1WithBudget(d, deletion, nil, budget); err != nil {
			return err
		}
		got, err := EncodeStateAsUpdateV1WithBudget(d, nil, nil)
		if err != nil || !bytes.Equal(want, got) || countLiveContentFormat(d) != 1 {
			t.Fatalf("remote formatting cleanup differs: %x / %x, err %v", got, want, err)
		}
		return nil
	}
	budget := &ProcessingBudget{}
	if err := run(budget); err != nil {
		t.Fatal(err)
	}
	if err := run(&ProcessingBudget{MaxWork: budget.WorkUsed() - 1}); !errors.Is(err, ErrProcessingBudgetExceeded) {
		t.Fatalf("unbounded cleanup: %v", err)
	}
}

func TestUnit_ForkIntegrationJSONBudget(t *testing.T) {
	// A 120-byte JSON string has a prefix that also looks like a lib0 Any tag.
	// Ambiguous wire probing must not construct values outside the budget.
	js := "[\"" + strings.Repeat("x", 116) + "\"]"
	enc := encoding.NewEncoder()
	enc.WriteVarUint(1)
	enc.WriteVarString(js)
	dec := encoding.NewDecoderWithBudget(enc.Bytes(), &encoding.DecodeBudget{MaxValues: 8})
	doc := New()
	defer doc.Destroy()
	if _, err := decodeContent(dec, doc, wireJSON); !errors.Is(err, encoding.ErrDecodeBudgetExceeded) {
		t.Fatalf("JSON limit: %v", err)
	}
	called := false
	meter := encoding.NewEncoderWithBudget(&encoding.EncodeBudget{})
	encodeContent(meter, NewContentJSON(forkIntegrationMarshaler{called: &called}), 0)
	if called || !errors.Is(meter.Err(), ErrSemanticReadUnsupported) {
		t.Fatalf("unadmitted JSON marshaler ran: called=%v err=%v", called, meter.Err())
	}
}

type forkIntegrationMarshaler struct{ called *bool }

func (v forkIntegrationMarshaler) MarshalJSON() ([]byte, error) {
	*v.called = true
	return []byte(`"value"`), nil
}
