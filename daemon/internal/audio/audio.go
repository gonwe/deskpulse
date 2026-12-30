package audio

import (
	"context"
	"encoding/binary"
	"io"
	"math"
	"net"
	"os/exec"
	"sync"
	"sync/atomic"
	"time"
)

type Bridge struct {
	micMu       sync.Mutex
	speakerMu   sync.Mutex
	micActive   atomic.Bool
	speakActive atomic.Bool
	micGainBits atomic.Uint64
	micLevelDB  atomic.Int32
}

func NewBridge(initialGain float64) *Bridge {
	b := &Bridge{}
	b.SetMicGain(initialGain)
	b.micLevelDB.Store(-90)
	return b
}

func (b *Bridge) SetMicGain(g float64) {
	if g < 0.5 {
		g = 0.5
	}
	if g > 6.0 {
		g = 6.0
	}
	b.micGainBits.Store(math.Float64bits(g))
}

func (b *Bridge) MicGain() float64 {
	return math.Float64frombits(b.micGainBits.Load())
}

func (b *Bridge) MicLevelDB() int {
	if !b.micActive.Load() {
		return -90
	}
	return int(b.micLevelDB.Load())
}

func (b *Bridge) MicActive() bool     { return b.micActive.Load() }
func (b *Bridge) SpeakerActive() bool { return b.speakActive.Load() }

// Serve streams raw 48kHz s16 PCM between the phone socket and PipeWire via pw-cat.
func (b *Bridge) Serve(ctx context.Context, conn net.Conn, kind string) error {
	mic := kind == "mic"
	if mic {
		b.micMu.Lock()
		defer b.micMu.Unlock()
		b.micActive.Store(true)
		defer b.micActive.Store(false)
	} else {
		b.speakerMu.Lock()
		defer b.speakerMu.Unlock()
		b.speakActive.Store(true)
		defer b.speakActive.Store(false)
	}

	name := "deskpulse_speaker"
	role := "Sink"
	desc := "DeskPulse_Phone_Speaker"
	flag := "-r"
	channels := "2"
	if mic {
		name = "deskpulse_mic"
		role = "Source"
		desc = "DeskPulse_Phone_Mic"
		flag = "-p"
		channels = "1"
	}

	props := "{ media.class = Audio/" + role +
		" node.name = " + name +
		" node.description = " + desc +
		" node.always-process = true node.virtual = true node.dont-reconnect = true }"

	cmdCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	cmd := exec.CommandContext(cmdCtx, "pw-cat", flag,
		"--raw", "--target", "0", "--rate", "48000",
		"--channels", channels, "--format", "s16", "--latency", "20ms",
		"-P", props, "-")

	if mic {
		stdin, err := cmd.StdinPipe()
		if err != nil {
			return err
		}
		if err := cmd.Start(); err != nil {
			return err
		}
		defer func() {
			_ = stdin.Close()
			cancel()
			_ = cmd.Wait()
		}()

		if _, err := conn.Write([]byte{'+'}); err != nil {
			return err
		}
		buf := make([]byte, 3840)
		var carry byte
		hasCarry := false
		for {
			_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
			n, err := conn.Read(buf)
			if n > 0 {
				chunk := buf[:n]
				if hasCarry {
					merged := make([]byte, n+1)
					merged[0] = carry
					copy(merged[1:], chunk)
					chunk = merged
					hasCarry = false
				}
				if len(chunk)%2 == 1 {
					carry = chunk[len(chunk)-1]
					hasCarry = true
					chunk = chunk[:len(chunk)-1]
				}
				if len(chunk) > 0 {
					db := applyGainAndLimiter(chunk, b.MicGain())
					b.micLevelDB.Store(int32(db))
					if _, werr := stdin.Write(chunk); werr != nil {
						return werr
					}
				}
			}
			if err != nil {
				return err
			}
		}
	}

	// Speaker: PipeWire virtual sink -> phone socket
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	defer func() {
		_ = stdout.Close()
		cancel()
		_ = cmd.Wait()
	}()

	if _, err := conn.Write([]byte{'+'}); err != nil {
		return err
	}

	// Watch for client close in background
	done := make(chan struct{})
	go func() {
		defer close(done)
		var b1 [16]byte
		for {
			_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
			_, err := conn.Read(b1[:])
			if err != nil {
				if ne, ok := err.(net.Error); ok && ne.Timeout() {
					select {
					case <-cmdCtx.Done():
						return
					default:
						continue
					}
				}
				cancel()
				return
			}
		}
	}()

	// Stream PCM chunks; send brief silence heartbeat if idle so Android read timeout doesn't trip
	chunks := make(chan []byte, 4)
	errCh := make(chan error, 1)
	go func() {
		for {
			buf := make([]byte, 3840)
			n, err := stdout.Read(buf)
			if n > 0 {
				chunks <- buf[:n]
			}
			if err != nil {
				errCh <- err
				return
			}
		}
	}()

	silence := make([]byte, 1920)
	idleTimer := time.NewTimer(500 * time.Millisecond)
	defer idleTimer.Stop()

	for {
		select {
		case <-cmdCtx.Done():
			return nil
		case err := <-errCh:
			if err == io.EOF {
				return nil
			}
			return err
		case data := <-chunks:
			if !idleTimer.Stop() {
				select {
				case <-idleTimer.C:
				default:
				}
			}
			idleTimer.Reset(500 * time.Millisecond)
			_ = conn.SetWriteDeadline(time.Now().Add(4 * time.Second))
			if _, err := conn.Write(data); err != nil {
				return err
			}
		case <-idleTimer.C:
			_ = conn.SetWriteDeadline(time.Now().Add(4 * time.Second))
			if _, err := conn.Write(silence); err != nil {
				return err
			}
			idleTimer.Reset(500 * time.Millisecond)
		}
	}
}

// applyGainAndLimiter boosts s16le mono PCM in-place with a smooth tanh soft limiter
// above 0.75 full-scale so desk voices sound full without digital clipping.
func applyGainAndLimiter(pcm []byte, gain float64) int {
	n := len(pcm) / 2
	if n == 0 {
		return -90
	}
	var sumSq float64
	for i := 0; i < n; i++ {
		raw := int16(binary.LittleEndian.Uint16(pcm[i*2:]))
		x := (float64(raw) / 32768.0) * gain
		// Smooth soft knee above ±0.75 so loud peaks compress gently instead of harsh clipping
		if x > 0.75 {
			x = 0.75 + 0.24*math.Tanh((x-0.75)/0.24)
		} else if x < -0.75 {
			x = -0.75 + 0.24*math.Tanh((x+0.75)/0.24)
		}
		if x > 0.999 {
			x = 0.999
		} else if x < -0.999 {
			x = -0.999
		}
		sumSq += x * x
		out := int16(math.Round(x * 32767.0))
		binary.LittleEndian.PutUint16(pcm[i*2:], uint16(out))
	}
	rms := math.Sqrt(sumSq / float64(n))
	if rms <= 1e-5 {
		return -90
	}
	db := int(math.Round(20.0 * math.Log10(rms)))
	if db < -90 {
		db = -90
	}
	return db
}
