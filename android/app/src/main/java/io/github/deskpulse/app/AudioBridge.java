package io.github.deskpulse.app;

import android.media.AudioAttributes;
import android.media.AudioFormat;
import android.media.AudioRecord;
import android.media.AudioTrack;
import android.media.MediaRecorder;
import java.io.DataInputStream;
import java.io.IOException;
import java.net.InetSocketAddress;
import java.net.Socket;

public final class AudioBridge {
    public interface Listener {
        void onStateChanged(boolean micOn, boolean speakerOn);
        void onError(String message);
    }

    private final Listener listener;
    private final Thread[] workers = new Thread[2];
    private final Socket[] links = new Socket[2];
    private volatile boolean micOn = false;
    private volatile boolean speakerOn = false;

    public AudioBridge(Listener listener) {
        this.listener = listener;
    }

    public boolean isMicOn() {
        return micOn;
    }

    public boolean isSpeakerOn() {
        return speakerOn;
    }

    public synchronized void toggle(boolean input, String host, int port, String token) {
        int idx = input ? 0 : 1;
        boolean next = input ? !micOn : !speakerOn;
        if (input) {
            micOn = next;
        } else {
            speakerOn = next;
        }
        cancel(idx);
        listener.onStateChanged(micOn, speakerOn);

        if (next) {
            if (host == null || host.isEmpty() || token == null || token.isEmpty()) {
                if (input) micOn = false; else speakerOn = false;
                listener.onStateChanged(micOn, speakerOn);
                listener.onError("尚未连接到电脑");
                return;
            }
            Thread t = new Thread(() -> runStream(input, host, port, token), input ? "dp-mic" : "dp-spk");
            workers[idx] = t;
            t.start();
        }
    }

    public synchronized void stopAll() {
        micOn = false;
        speakerOn = false;
        cancel(0);
        cancel(1);
        listener.onStateChanged(false, false);
    }

    private synchronized void cancel(int idx) {
        workers[idx] = null;
        if (links[idx] != null) {
            try {
                links[idx].close();
            } catch (IOException ignored) {
            }
            links[idx] = null;
        }
    }

    private void runStream(boolean input, String host, int port, String token) {
        int idx = input ? 0 : 1;
        AudioRecord record = null;
        AudioTrack track = null;
        try (Socket s = openSocket(host, port, token, input ? "mic" : "speaker")) {
            synchronized (this) {
                if (workers[idx] != Thread.currentThread()) {
                    return;
                }
                links[idx] = s;
            }

            byte[] buf = new byte[1920];
            if (input) {
                int minBuf = AudioRecord.getMinBufferSize(
                        48000, AudioFormat.CHANNEL_IN_MONO, AudioFormat.ENCODING_PCM_16BIT);
                // VOICE_RECOGNITION uses far-field dictation tuning instead of near-field handset VoIP attenuation
                record = new AudioRecord(
                        MediaRecorder.AudioSource.VOICE_RECOGNITION,
                        48000,
                        AudioFormat.CHANNEL_IN_MONO,
                        AudioFormat.ENCODING_PCM_16BIT,
                        Math.max(9600, minBuf));
                if (record.getState() != AudioRecord.STATE_INITIALIZED) {
                    record.release();
                    record = new AudioRecord(
                            MediaRecorder.AudioSource.MIC,
                            48000,
                            AudioFormat.CHANNEL_IN_MONO,
                            AudioFormat.ENCODING_PCM_16BIT,
                            Math.max(9600, minBuf));
                }
                record.startRecording();
                while (micOn && workers[idx] == Thread.currentThread()) {
                    int n = record.read(buf, 0, 960);
                    if (n <= 0) break;
                    s.getOutputStream().write(buf, 0, n);
                }
            } else {
                int minBuf = AudioTrack.getMinBufferSize(
                        48000, AudioFormat.CHANNEL_OUT_STEREO, AudioFormat.ENCODING_PCM_16BIT);
                track = new AudioTrack.Builder()
                        .setAudioAttributes(new AudioAttributes.Builder()
                                .setUsage(AudioAttributes.USAGE_MEDIA)
                                .setContentType(AudioAttributes.CONTENT_TYPE_MUSIC)
                                .build())
                        .setAudioFormat(new AudioFormat.Builder()
                                .setEncoding(AudioFormat.ENCODING_PCM_16BIT)
                                .setSampleRate(48000)
                                .setChannelMask(AudioFormat.CHANNEL_OUT_STEREO)
                                .build())
                        .setBufferSizeInBytes(Math.max(11520, minBuf))
                        .setTransferMode(AudioTrack.MODE_STREAM)
                        .build();
                track.play();
                DataInputStream in = new DataInputStream(s.getInputStream());
                while (speakerOn && workers[idx] == Thread.currentThread()) {
                    in.readFully(buf);
                    track.write(buf, 0, buf.length);
                }
            }
        } catch (Exception e) {
            boolean stillWanted = input ? micOn : speakerOn;
            if (stillWanted) {
                listener.onError("音频连接已断开");
            }
        } finally {
            if (track != null) {
                try { track.release(); } catch (Exception ignored) {}
            }
            if (record != null) {
                try { record.release(); } catch (Exception ignored) {}
            }
            synchronized (this) {
                if (workers[idx] == Thread.currentThread()) {
                    workers[idx] = null;
                    links[idx] = null;
                    if (input) micOn = false; else speakerOn = false;
                    listener.onStateChanged(micOn, speakerOn);
                }
            }
        }
    }

    private static Socket openSocket(String host, int port, String token, String kind) throws IOException {
        Socket s = new Socket();
        s.connect(new InetSocketAddress(host, port), 3000);
        s.setTcpNoDelay(true);
        s.setSoTimeout(5500);
        s.getOutputStream().write((token + " " + kind + "\n").getBytes("US-ASCII"));
        int ack = s.getInputStream().read();
        if (ack != '+') {
            s.close();
            throw new IOException("Handshake rejected");
        }
        return s;
    }
}
