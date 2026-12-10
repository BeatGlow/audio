package songlengths

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"os"
	"testing"
)

// benchKeys returns every key of the bundled database in a fixed shuffled
// order, so that consecutive lookups do not walk the table sequentially.
func benchKeys(b testing.TB) [][16]byte {
	ref := readReference(b)
	keys := make([][16]byte, len(ref))
	for i, e := range ref {
		keys[i] = e.key
	}
	rng := rand.New(rand.NewPCG(7, 8))
	rng.Shuffle(len(keys), func(i, j int) { keys[i], keys[j] = keys[j], keys[i] })
	return keys
}

func BenchmarkLookupHit(b *testing.B) {
	keys := benchKeys(b)
	db := Builtin()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, ok := db.Lookup(keys[i%len(keys)]); !ok {
			b.Fatal("miss")
		}
	}
}

func BenchmarkLookupMiss(b *testing.B) {
	keys := benchKeys(b)
	miss := make([][16]byte, len(keys))
	for i, k := range keys {
		k[0] ^= 0x5a
		k[3] ^= 0xa5
		miss[i] = k
	}
	db := Builtin()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		db.Lookup(miss[i%len(miss)])
	}
}

func BenchmarkParse(b *testing.B) {
	raw, err := os.ReadFile("Songlengths.md5")
	if err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(len(raw)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := Parse(bytes.NewReader(raw)); err != nil {
			b.Fatal(err)
		}
	}
}

func benchSID(b *testing.B) []byte {
	sid, err := os.ReadFile("../../testdata/Guldkornekspressen_Jingles.sid")
	if err != nil {
		b.Fatal(err)
	}
	return sid
}

func BenchmarkMD5(b *testing.B) {
	sid := benchSID(b)
	b.SetBytes(int64(len(sid)))
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		MD5(sid)
	}
}

func BenchmarkLegacyMD5(b *testing.B) {
	sid := benchSID(b)
	b.SetBytes(int64(len(sid)))
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, ok := LegacyMD5(sid); !ok {
			b.Fatal("not a SID")
		}
	}
}

func BenchmarkLookupFile(b *testing.B) {
	sid := benchSID(b)
	db := Builtin()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, ok := db.LookupFile(sid); !ok {
			b.Fatal("miss")
		}
	}
}

// BenchmarkRestartInterval compares index spacings. The extra metric is the
// size of the restart index in bytes.
func BenchmarkRestartInterval(b *testing.B) {
	raw, err := os.ReadFile("Songlengths.md5")
	if err != nil {
		b.Fatal(err)
	}
	keys := benchKeys(b)
	for shift := uint(3); shift <= 9; shift++ {
		p := parseText(raw)
		es, _ := p.unique(true)
		table, index := encode(es, p.slab, shift)
		db := newDB(string(table), string(index), shift)
		b.Run(fmt.Sprintf("N=%d", 1<<shift), func(b *testing.B) {
			b.ReportMetric(float64(len(index)), "index-bytes")
			for i := 0; i < b.N; i++ {
				db.Lookup(keys[i%len(keys)])
			}
		})
	}
}
