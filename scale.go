package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go.bug.st/serial"
)

const retryDelay = 3 * time.Second

// Scale читает вес из COM-порта и отдаёт его по HTTP (GET / -> число).
type Scale struct {
	weight atomic.Int64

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

func (s *Scale) Weight() int { return int(s.weight.Load()) }

func (s *Scale) setWeight(w int) {
	s.weight.Store(int64(w))
	if s.OnWeight != nil {
		s.OnWeight(w)
	}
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
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintf(w, "%v", s.Weight())
	})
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
	buff := make([]byte, 6)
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
		weightTmp := weightFromBug(buff)
		bits := make([]string, len(buff))
		for i, b := range buff {
			bits[i] = fmt.Sprintf("%08b", b)
		}
		note := "корректно"
		if abs(s.Weight()-weightTmp) > 10 {
			s.setWeight(weightTmp)
		} else {
			note += ", но значение близко к предыдущему"
		}
		log.Printf("Данные получены: %v : %v : %v", weightTmp, strings.Join(bits, " "), note)
	}
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

// weightFromBug разбирает вес из первых трёх байт (BCD, младшие разряды первыми).
func weightFromBug(buff []byte) int {
	weight1, _ := strconv.Atoi(fmt.Sprintf("%x", buff[0]))
	weight2, _ := strconv.Atoi(fmt.Sprintf("%x", uint(buff[1])))
	weight2 *= 100
	weight3, _ := strconv.Atoi(fmt.Sprintf("%x", uint(buff[2])))
	weight3 *= 10000
	return weight1 + weight2 + weight3
}

func ListPorts() []string {
	ports, err := serial.GetPortsList()
	if err != nil {
		log.Printf("Не получается получить список COM-портов: %v", err)
	}
	return ports
}
