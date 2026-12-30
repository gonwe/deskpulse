package audio

import (
	"context"
	"io"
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
}

func NewBridge() *Bridge {
	return &Bridge{}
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
		for {
			_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
			n, err := conn.Read(buf)
			if n > 0 {
				if _, werr := stdin.Write(buf[:n]); werr != nil {
					return werr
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
