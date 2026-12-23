package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"go.bug.st/serial"
)

const (
	retryDelay = 3 * time.Second
	// maxWeightAge — сколько последний вес считается текущим без новых данных.
	maxWeightAge = 30 * time.Second
)

// Scale читает вес из COM-порта и отдаёт его по HTTP (GET / -> число,
// 503, если свежего веса нет).
type Scale struct {
	weightMu   sync.Mutex
	weight     int
	receivedAt time.Time // время последнего корректного пакета, даже если вес не изменился

	// OnWeight и OnStatus вызываются из фоновых горутин.
	OnWeight func(weight int)
	OnStatus func(status string)

	serialMu     sync.Mutex
	serialCancel context.CancelFunc
	serialDone   chan struct{}

	httpMu     sync.Mutex
	httpServer *http.Server
	httpDone   chan struct{}
}

// Weight возвращает вес и false, если вес неизвестен: данных ещё не было
// или последние пришли больше maxWeightAge назад.
func (s *Scale) Weight() (int, bool) { return s.weightAt(time.Now()) }

func (s *Scale) weightAt(now time.Time) (int, bool) {
	s.weightMu.Lock()
	defer s.weightMu.Unlock()
	return s.weight, s.fresh(now)
}

// fresh вызывается под weightMu.
func (s *Scale) fresh(now time.Time) bool {
	return !s.receivedAt.IsZero() && now.Sub(s.receivedAt) <= maxWeightAge
}

// received учитывает корректный пакет. Колебания до 10 не меняют вес, но
// продлевают его свежесть; после устаревания принимается любое значение.
func (s *Scale) received(w int, now time.Time) (changed bool) {
	s.weightMu.Lock()
	changed = !s.fresh(now) || abs(s.weight-w) > 10
	if changed {
		s.weight = w
	}
	s.receivedAt = now
	s.weightMu.Unlock()
	if changed && s.OnWeight != nil {
		s.OnWeight(w)
	}
	return changed
}

// forget сбрасывает вес: после смены настроек он мог прийти с другого порта.
func (s *Scale) forget() {
	s.weightMu.Lock()
	s.receivedAt = time.Time{}
	s.weightMu.Unlock()
}

func (s *Scale) serveWeight(w http.ResponseWriter, _ *http.Request) {
	weight, ok := s.Weight()
	if !ok {
		http.Error(w, "нет свежих данных от весов", http.StatusServiceUnavailable)
		return
	}
	_, _ = fmt.Fprint(w, weight)
}

func (s *Scale) status(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	log.Println(msg)
	if s.OnStatus != nil {
		s.OnStatus(msg)
	}
}

// Apply (пере)запускает чтение COM-порта и HTTP-сервер с новыми настройками.
func (s *Scale) Apply(cfg Config) {
	s.restartHTTP(cfg.HTTPPort)
	s.restartSerial(cfg)
}

// Stop останавливает чтение порта и HTTP-сервер.
func (s *Scale) Stop() {
	s.restartSerial(Config{})
	s.restartHTTP(0)
}

func (s *Scale) restartHTTP(port int) {
	s.httpMu.Lock()
	defer s.httpMu.Unlock()
	if s.httpServer != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = s.httpServer.Shutdown(ctx)
		cancel()
		<-s.httpDone
		s.httpServer = nil
	}
	if port == 0 {
		return
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.serveWeight)
	srv := &http.Server{Addr: ":" + strconv.Itoa(port), Handler: mux}
	done := make(chan struct{})
	s.httpServer, s.httpDone = srv, done
	go func() {
		defer close(done)
		for {
			log.Printf("Запускаем HTTP-сервер на порту %v", port)
			ln, err := net.Listen("tcp", srv.Addr)
			if err == nil {
				err = srv.Serve(ln)
			}
			if errors.Is(err, http.ErrServerClosed) {
				return
			}
			log.Printf("Проблемы с HTTP-портом %v: %v", port, err)
			time.Sleep(retryDelay)
		}
	}()
}

func (s *Scale) restartSerial(cfg Config) {
	s.serialMu.Lock()
	defer s.serialMu.Unlock()
	if s.serialCancel != nil {
		s.serialCancel()
		<-s.serialDone
		s.serialCancel = nil
	}
	s.forget()
	if cfg.Port == "" {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	s.serialCancel, s.serialDone = cancel, done
	go func() {
		defer close(done)
		for {
			s.readPort(ctx, cfg)
			select {
			case <-ctx.Done():
				return
			case <-time.After(retryDelay):
			}
		}
	}()
}

func (s *Scale) readPort(ctx context.Context, cfg Config) {
	port, err := serial.Open(cfg.Port, &serial.Mode{BaudRate: cfg.BaudRate})
	if err != nil {
		s.status("Не получается открыть %v (%v): %v", cfg.Port, cfg.BaudRate, err)
		return
	}
	defer port.Close()
	// Close разблокирует Read при отмене контекста.
	stop := context.AfterFunc(ctx, func() { _ = port.Close() })
	defer stop()
	_ = port.SetReadTimeout(time.Second)

	s.status("Слушаем %v : %v", cfg.Port, cfg.BaudRate)
	var parser frameParser
	buff := make([]byte, 64)
	for {
		n, err := port.Read(buff)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			s.status("Проблемы с данными на %v: %v", cfg.Port, err)
			return
		}
		if n == 0 {
			continue // таймаут чтения
		}
		frames, skipped := parser.Feed(buff[:n])
		if len(skipped) > 0 {
			log.Printf("Пропущены байты вне пакета: % x", skipped)
		}
		for _, frame := range frames {
			s.handleFrame(frame)
		}
	}
}

func (s *Scale) handleFrame(frame []byte) {
	weight, err := parseWeight(frame)
	if err != nil {
		log.Printf("Пакет отброшен: % x : %v", frame, err)
		return
	}
	note := "корректно"
	if !s.received(weight, time.Now()) {
		note += ", но значение близко к предыдущему"
	}
	log.Printf("Данные получены: %v : %08b : %v", weight, frame, note)
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

// frameSize — длина пакета весов: 3 байта веса, байт состояния, CR LF.
const frameSize = 6

// frameParser собирает пакеты из потока: Read может вернуть часть пакета
// или несколько сразу. Граница пакета определяется по CR LF в конце.
type frameParser struct {
	buf []byte
}

// Feed возвращает целые пакеты и байты, пропущенные при поиске границы.
func (p *frameParser) Feed(data []byte) (frames [][]byte, skipped []byte) {
	p.buf = append(p.buf, data...)
	for len(p.buf) >= frameSize {
		if p.buf[frameSize-2] == '\r' && p.buf[frameSize-1] == '\n' {
			frames = append(frames, append([]byte(nil), p.buf[:frameSize]...))
			p.buf = p.buf[frameSize:]
		} else {
			skipped = append(skipped, p.buf[0])
			p.buf = p.buf[1:]
		}
	}
	return frames, skipped
}

// parseWeight разбирает вес из первых трёх байт (BCD, младшие разряды первыми).
func parseWeight(frame []byte) (int, error) {
	if len(frame) != frameSize {
		return 0, fmt.Errorf("длина пакета %v вместо %v", len(frame), frameSize)
	}
	weight := 0
	for i := 2; i >= 0; i-- {
		hi, lo := int(frame[i]>>4), int(frame[i]&0x0f)
		if hi > 9 || lo > 9 {
			return 0, fmt.Errorf("байт %02x не BCD", frame[i])
		}
		weight = weight*100 + hi*10 + lo
	}
	return weight, nil
}

func ListPorts() []string {
	ports, err := serial.GetPortsList()
	if err != nil {
		log.Printf("Не получается получить список COM-портов: %v", err)
	}
	return ports
}
