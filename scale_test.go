package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestParseWeight(t *testing.T) {
	for _, c := range []struct {
		frame []byte
		want  int
		ok    bool
	}{
		{[]byte{0x35, 0, 0, 0, '\r', '\n'}, 35, true},
		{[]byte{0x40, 0, 0, 0x20, '\r', '\n'}, 40, true},
		{[]byte{0x00, 0x01, 0, 0, '\r', '\n'}, 100, true},
		{[]byte{0x56, 0x34, 0x12, 0, '\r', '\n'}, 123456, true},
		{[]byte{0x0d, 0, 0, 0, '\r', '\n'}, 0, false},
		{[]byte{0x35, 0}, 0, false},
	} {
		got, err := parseWeight(c.frame)
		if got != c.want || (err == nil) != c.ok {
			t.Errorf("parseWeight(% x) = %v, %v", c.frame, got, err)
		}
	}
}

func TestFrameParser(t *testing.T) {
	a := []byte{0x35, 0x12, 0, 0, '\r', '\n'}
	b := []byte{0x40, 0, 0, 0x20, '\r', '\n'}
	// Начинаем с хвоста чужого пакета, дальше два целых.
	stream := append(append([]byte{0x20, '\r', '\n'}, a...), b...)

	for size := 1; size <= len(stream); size++ {
		var p frameParser
		var frames [][]byte
		var skipped []byte
		for i := 0; i < len(stream); i += size {
			f, s := p.Feed(stream[i:min(i+size, len(stream))])
			frames = append(frames, f...)
			skipped = append(skipped, s...)
		}
		if len(frames) != 2 || !bytes.Equal(frames[0], a) || !bytes.Equal(frames[1], b) {
			t.Errorf("куски по %v: пакеты % x", size, frames)
		}
		if !bytes.Equal(skipped, stream[:3]) {
			t.Errorf("куски по %v: пропущено % x", size, skipped)
		}
	}
}

func TestWeightAge(t *testing.T) {
	s := &Scale{}
	t0 := time.Now()
	check := func(after time.Duration, want int, wantOK bool) {
		t.Helper()
		got, ok := s.weightAt(t0.Add(after))
		if ok != wantOK || (ok && got != want) {
			t.Errorf("через %v: %v, %v", after, got, ok)
		}
	}
	check(0, 0, false)
	s.received(1000, t0)
	check(30*time.Second, 1000, true)
	check(30*time.Second+1, 0, false)

	// Близкое значение не меняет вес, но продлевает свежесть.
	s.received(1005, t0.Add(20*time.Second))
	check(50*time.Second, 1000, true)
	check(51*time.Second, 0, false)

	// После устаревания принимается и близкое значение.
	s.received(1005, t0.Add(60*time.Second))
	check(60*time.Second, 1005, true)
}

func TestServeWeight(t *testing.T) {
	s := &Scale{}
	get := func() *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		s.serveWeight(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		return rec
	}
	if rec := get(); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("без данных: %v", rec.Code)
	}
	s.received(0, time.Now())
	if rec := get(); rec.Code != http.StatusOK || rec.Body.String() != "0" {
		t.Errorf("вес 0: %v %q", rec.Code, rec.Body)
	}
	s.received(1235, time.Now())
	if rec := get(); rec.Code != http.StatusOK || rec.Body.String() != "1235" {
		t.Errorf("вес 1235: %v %q", rec.Code, rec.Body)
	}
	s.received(1235, time.Now().Add(-31*time.Second))
	if rec := get(); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("устаревший вес: %v", rec.Code)
	}
}
