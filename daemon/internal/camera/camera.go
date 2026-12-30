package camera

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type Status struct {
	Active     bool   `json:"active"`
	Facing     string `json:"facing"` // "front" or "back"
	FPS        int    `json:"fps"`
	V4L2Device string `json:"v4l2_device"`
	V4L2Active bool   `json:"v4l2_active"`
}

type Bridge struct {
	streamMu   sync.Mutex
	active     atomic.Bool
	v4l2Active atomic.Bool

	mu         sync.RWMutex
	facing     string
	fps        int
	v4l2Device string
	lastJPEG   []byte
	lastAt     time.Time
	subs       map[chan []byte]struct{}
}

func NewBridge() *Bridge {
	return &Bridge{
		facing: "front",
		subs:   make(map[chan []byte]struct{}),
	}
}

func (b *Bridge) Status() Status {
	b.mu.RLock()
	defer b.mu.RUnlock()
	dev := b.v4l2Device
	if dev == "" {
		dev = DetectLoopbackDevice("")
	}
	return Status{
		Active:     b.active.Load(),
		Facing:     b.facing,
		FPS:        b.fps,
		V4L2Device: dev,
		V4L2Active: b.v4l2Active.Load(),
	}
}

func (b *Bridge) LatestJPEG() ([]byte, bool) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	if !b.active.Load() || len(b.lastJPEG) == 0 || time.Since(b.lastAt) > 5*time.Second {
		return nil, false
	}
	cp := make([]byte, len(b.lastJPEG))
	copy(cp, b.lastJPEG)
	return cp, true
}

func (b *Bridge) ServeHTTPMJPEG(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "multipart/x-mixed-replace; boundary=deskpulseframe")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)

	ch := make(chan []byte, 2)
	b.mu.Lock()
	b.subs[ch] = struct{}{}
	initial := b.lastJPEG
	b.mu.Unlock()

	defer func() {
		b.mu.Lock()
		delete(b.subs, ch)
		b.mu.Unlock()
	}()

	writeFrame := func(jpg []byte) error {
		header := fmt.Sprintf("--deskpulseframe\r\nContent-Type: image/jpeg\r\nContent-Length: %d\r\n\r\n", len(jpg))
		if _, err := io.WriteString(w, header); err != nil {
			return err
		}
		if _, err := w.Write(jpg); err != nil {
			return err
		}
		if _, err := io.WriteString(w, "\r\n"); err != nil {
			return err
		}
		flusher.Flush()
		return nil
	}

	if len(initial) > 0 && b.active.Load() {
		if err := writeFrame(initial); err != nil {
			return
		}
	}

	for {
		select {
		case <-r.Context().Done():
			return
		case jpg := <-ch:
			if err := writeFrame(jpg); err != nil {
				return
			}
		}
	}
}

// Serve handles an incoming authenticated phone camera stream:
// [4-byte big-endian length][JPEG payload] repeated.
func (b *Bridge) Serve(ctx context.Context, conn net.Conn, facing, preferredV4L2 string) error {
	b.streamMu.Lock()
	defer b.streamMu.Unlock()

	if facing != "back" {
		facing = "front"
	}

	b.active.Store(true)
	b.mu.Lock()
	b.facing = facing
	b.fps = 0
	b.mu.Unlock()

	defer func() {
		b.active.Store(false)
		b.v4l2Active.Store(false)
		b.mu.Lock()
		b.fps = 0
		b.lastJPEG = nil
		b.mu.Unlock()
	}()

	if _, err := conn.Write([]byte{'+'}); err != nil {
		return err
	}

	// Optional V4L2 loopback webcam sink via ffmpeg if /dev/videoX exists
	var ffCmd *exec.Cmd
	var ffIn io.WriteCloser
	vdev := DetectLoopbackDevice(preferredV4L2)
	b.mu.Lock()
	b.v4l2Device = vdev
	b.mu.Unlock()

	if vdev != "" {
		if ffBin, err := exec.LookPath("ffmpeg"); err == nil {
			ffCtx, ffCancel := context.WithCancel(ctx)
			defer ffCancel()
			ffCmd = exec.CommandContext(ffCtx, ffBin,
				"-hide_banner", "-loglevel", "error",
				"-f", "mjpeg", "-i", "pipe:0",
				"-vf", "format=yuyv422",
				"-f", "v4l2", vdev)
			if stdin, err := ffCmd.StdinPipe(); err == nil {
				if err := ffCmd.Start(); err == nil {
					ffIn = stdin
					b.v4l2Active.Store(true)
					log.Printf("camera: streaming phone (%s) to virtual webcam %s", facing, vdev)
					defer func() {
						_ = ffIn.Close()
						ffCancel()
						_ = ffCmd.Wait()
					}()
				} else {
					_ = stdin.Close()
					log.Printf("camera: ffmpeg v4l2 start failed (%v); MJPEG HTTP preview still active", err)
				}
			}
		}
	} else {
		log.Printf("camera: phone (%s) connected (MJPEG active; load v4l2loopback for /dev/video webcam)", facing)
	}

	var lenBuf [4]byte
	frameCount := 0
	fpsWindow := time.Now()

	for {
		select {
		case <-ctx.Done():
			return nil
		default:
		}
		_ = conn.SetReadDeadline(time.Now().Add(6 * time.Second))
		if _, err := io.ReadFull(conn, lenBuf[:]); err != nil {
			return err
		}
		size := binary.BigEndian.Uint32(lenBuf[:])
		if size == 0 || size > 4*1024*1024 {
			return fmt.Errorf("invalid frame size %d", size)
		}
		jpg := make([]byte, size)
		if _, err := io.ReadFull(conn, jpg); err != nil {
			return err
		}

		frameCount++
		if dt := time.Since(fpsWindow); dt >= time.Second {
			fps := int(float64(frameCount) / dt.Seconds())
			frameCount = 0
			fpsWindow = time.Now()
			b.mu.Lock()
			b.fps = fps
			b.mu.Unlock()
		}

		b.mu.Lock()
		b.lastJPEG = jpg
		b.lastAt = time.Now()
		for ch := range b.subs {
			select {
			case ch <- jpg:
			default:
			}
		}
		b.mu.Unlock()

		if ffIn != nil {
			if _, err := ffIn.Write(jpg); err != nil {
				_ = ffIn.Close()
				ffIn = nil
				b.v4l2Active.Store(false)
			}
		}
	}
}

func DetectLoopbackDevice(preferred string) string {
	preferred = strings.TrimSpace(preferred)
	if preferred != "" {
		if _, err := os.Stat(preferred); err == nil {
			return preferred
		}
	}
	entries, err := filepath.Glob("/sys/class/video4linux/video*")
	if err != nil {
		return ""
	}
	var fallback string
	for _, dir := range entries {
		nameBytes, err := os.ReadFile(filepath.Join(dir, "name"))
		if err != nil {
			continue
		}
		name := strings.ToLower(strings.TrimSpace(string(nameBytes)))
		dev := "/dev/" + filepath.Base(dir)
		if strings.Contains(name, "deskpulse") {
			return dev
		}
		if strings.Contains(name, "loopback") || strings.Contains(name, "dummy") || strings.Contains(name, "virtual") {
			if fallback == "" {
				fallback = dev
			}
		}
	}
	return fallback
}
