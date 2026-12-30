package io.github.deskpulse.app;

import android.annotation.SuppressLint;
import android.content.Context;
import android.graphics.ImageFormat;
import android.graphics.Rect;
import android.graphics.YuvImage;
import android.hardware.camera2.CameraCaptureSession;
import android.hardware.camera2.CameraCharacteristics;
import android.hardware.camera2.CameraDevice;
import android.hardware.camera2.CameraManager;
import android.hardware.camera2.CaptureRequest;
import android.hardware.camera2.params.StreamConfigurationMap;
import android.media.Image;
import android.media.ImageReader;
import android.os.Handler;
import android.os.HandlerThread;
import android.util.Size;
import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.OutputStream;
import java.net.InetSocketAddress;
import java.net.Socket;
import java.nio.ByteBuffer;
import java.util.Collections;
import java.util.concurrent.ArrayBlockingQueue;

public final class CameraBridge {
    public interface Listener {
        void onCameraStateChanged(boolean active, String facing);
        void onCameraError(String msg);
    }

    private final Context ctx;
    private final Listener listener;

    private volatile boolean running = false;
    private volatile String facing = "front";
    private volatile long lastSentMs = 0L;

    private HandlerThread camThread;
    private Handler camHandler;
    private CameraDevice cameraDevice;
    private CameraCaptureSession session;
    private ImageReader reader;
    private Socket socket;
    private Thread netThread;
    private final ArrayBlockingQueue<byte[]> queue = new ArrayBlockingQueue<>(2);

    public CameraBridge(Context ctx, Listener listener) {
        this.ctx = ctx.getApplicationContext();
        this.listener = listener;
    }

    public boolean isActive() {
        return running;
    }

    public String getFacing() {
        return facing;
    }

    public synchronized void start(String host, int port, String token, String wantFacing) {
        stop();
        if (host == null || host.isEmpty() || token == null || token.isEmpty()) {
            listener.onCameraError("尚未连接到电脑");
            return;
        }
        facing = "back".equals(wantFacing) ? "back" : "front";
        running = true;
        queue.clear();
        listener.onCameraStateChanged(true, facing);

        netThread = new Thread(() -> runNetwork(host, port, token, facing), "dp-cam-net");
        netThread.start();
    }

    public synchronized void stop() {
        boolean was = running;
        running = false;
        closeSocket();
        closeCamera();
        queue.clear();
        if (netThread != null) {
            netThread.interrupt();
            netThread = null;
        }
        if (was) {
            listener.onCameraStateChanged(false, facing);
        }
    }

    private void runNetwork(String host, int port, String token, String curFacing) {
        try {
            Socket s = new Socket();
            s.connect(new InetSocketAddress(host, port), 3000);
            s.setTcpNoDelay(true);
            s.setSoTimeout(5000);
            String kind = "back".equals(curFacing) ? "cam_back" : "cam_front";
            OutputStream out = s.getOutputStream();
            out.write((token + " " + kind + "\n").getBytes("US-ASCII"));
            out.flush();
            int ack = s.getInputStream().read();
            if (ack != '+') {
                s.close();
                throw new IOException("Handshake rejected");
            }
            synchronized (this) {
                if (!running) {
                    s.close();
                    return;
                }
                socket = s;
            }

            openCamera(curFacing);

            byte[] hdr = new byte[4];
            while (running) {
                byte[] jpg = queue.take();
                if (!running) break;
                int len = jpg.length;
                hdr[0] = (byte) ((len >>> 24) & 0xFF);
                hdr[1] = (byte) ((len >>> 16) & 0xFF);
                hdr[2] = (byte) ((len >>> 8) & 0xFF);
                hdr[3] = (byte) (len & 0xFF);
                out.write(hdr);
                out.write(jpg);
                out.flush();
            }
        } catch (InterruptedException ignored) {
        } catch (Exception e) {
            if (running) {
                listener.onCameraError("摄像头推流断开");
            }
        } finally {
            stop();
        }
    }

    @SuppressLint("MissingPermission")
    private synchronized void openCamera(String curFacing) throws Exception {
        CameraManager mgr = (CameraManager) ctx.getSystemService(Context.CAMERA_SERVICE);
        if (mgr == null) throw new IOException("No CameraManager");
        int wantLens = "back".equals(curFacing)
                ? CameraCharacteristics.LENS_FACING_BACK
                : CameraCharacteristics.LENS_FACING_FRONT;

        String camId = null;
        for (String id : mgr.getCameraIdList()) {
            CameraCharacteristics ch = mgr.getCameraCharacteristics(id);
            Integer lens = ch.get(CameraCharacteristics.LENS_FACING);
            if (lens != null && lens == wantLens) {
                camId = id;
                break;
            }
        }
        if (camId == null) {
            String[] ids = mgr.getCameraIdList();
            if (ids.length == 0) throw new IOException("No camera found");
            camId = ids[0];
        }

        CameraCharacteristics ch = mgr.getCameraCharacteristics(camId);
        StreamConfigurationMap map = ch.get(CameraCharacteristics.SCALER_STREAM_CONFIGURATION_MAP);
        Size chosen = new Size(1280, 720);
        if (map != null) {
            Size[] sizes = map.getOutputSizes(ImageFormat.YUV_420_888);
            if (sizes != null && sizes.length > 0) {
                chosen = pickBestSize(sizes, 1280, 720);
            }
        }

        camThread = new HandlerThread("dp-cam");
        camThread.start();
        camHandler = new Handler(camThread.getLooper());

        reader = ImageReader.newInstance(chosen.getWidth(), chosen.getHeight(), ImageFormat.YUV_420_888, 2);
        reader.setOnImageAvailableListener(r -> {
            Image img = r.acquireLatestImage();
            if (img == null) return;
            try {
                if (!running) return;
                long now = System.currentTimeMillis();
                if (now - lastSentMs < 50) return; // cap ~20 FPS for smooth low-CPU streaming
                lastSentMs = now;
                byte[] jpg = yuvToJpeg(img, 72);
                if (jpg != null) {
                    if (!queue.offer(jpg)) {
                        queue.poll();
                        queue.offer(jpg);
                    }
                }
            } catch (Exception ignored) {
            } finally {
                img.close();
            }
        }, camHandler);

        mgr.openCamera(camId, new CameraDevice.StateCallback() {
            @Override
            public void onOpened(CameraDevice cam) {
                synchronized (CameraBridge.this) {
                    if (!running || reader == null) {
                        cam.close();
                        return;
                    }
                    cameraDevice = cam;
                    try {
                        CaptureRequest.Builder req = cam.createCaptureRequest(CameraDevice.TEMPLATE_PREVIEW);
                        req.addTarget(reader.getSurface());
                        req.set(CaptureRequest.CONTROL_AF_MODE, CaptureRequest.CONTROL_AF_MODE_CONTINUOUS_VIDEO);
                        req.set(CaptureRequest.CONTROL_AE_MODE, CaptureRequest.CONTROL_AE_MODE_ON);
                        cam.createCaptureSession(Collections.singletonList(reader.getSurface()),
                                new CameraCaptureSession.StateCallback() {
                                    @Override
                                    public void onConfigured(CameraCaptureSession s) {
                                        synchronized (CameraBridge.this) {
                                            if (!running || cameraDevice == null) return;
                                            session = s;
                                            try {
                                                s.setRepeatingRequest(req.build(), null, camHandler);
                                            } catch (Exception ignored) {
                                            }
                                        }
                                    }

                                    @Override
                                    public void onConfigureFailed(CameraCaptureSession s) {
                                        listener.onCameraError("摄像头配置失败");
                                        stop();
                                    }
                                }, camHandler);
                    } catch (Exception e) {
                        listener.onCameraError("无法开启摄像头");
                        stop();
                    }
                }
            }

            @Override
            public void onDisconnected(CameraDevice cam) {
                cam.close();
                stop();
            }

            @Override
            public void onError(CameraDevice cam, int error) {
                cam.close();
                listener.onCameraError("摄像头错误 (" + error + ")");
                stop();
            }
        }, camHandler);
    }

    private synchronized void closeCamera() {
        if (session != null) {
            try { session.close(); } catch (Exception ignored) {}
            session = null;
        }
        if (cameraDevice != null) {
            try { cameraDevice.close(); } catch (Exception ignored) {}
            cameraDevice = null;
        }
        if (reader != null) {
            try { reader.close(); } catch (Exception ignored) {}
            reader = null;
        }
        if (camThread != null) {
            camThread.quitSafely();
            camThread = null;
            camHandler = null;
        }
    }

    private synchronized void closeSocket() {
        if (socket != null) {
            try { socket.close(); } catch (IOException ignored) {}
            socket = null;
        }
    }

    private static Size pickBestSize(Size[] sizes, int targetW, int targetH) {
        Size best = sizes[0];
        int bestScore = Integer.MAX_VALUE;
        for (Size s : sizes) {
            if (s.getWidth() > 1920 || s.getHeight() > 1080) continue;
            int score = Math.abs(s.getWidth() - targetW) + Math.abs(s.getHeight() - targetH);
            if (score < bestScore) {
                bestScore = score;
                best = s;
            }
        }
        return best;
    }

    private static byte[] yuvToJpeg(Image image, int quality) {
        int width = image.getWidth();
        int height = image.getHeight();
        byte[] nv21 = new byte[width * height * 3 / 2];

        Image.Plane yPlane = image.getPlanes()[0];
        Image.Plane uPlane = image.getPlanes()[1];
        Image.Plane vPlane = image.getPlanes()[2];

        ByteBuffer yBuf = yPlane.getBuffer();
        ByteBuffer uBuf = uPlane.getBuffer();
        ByteBuffer vBuf = vPlane.getBuffer();

        int yRowStride = yPlane.getRowStride();
        int pos = 0;
        for (int row = 0; row < height; row++) {
            yBuf.position(row * yRowStride);
            yBuf.get(nv21, pos, width);
            pos += width;
        }

        int uvRowStride = vPlane.getRowStride();
        int uvPixelStride = vPlane.getPixelStride();
        int halfH = height / 2;
        int halfW = width / 2;
        for (int row = 0; row < halfH; row++) {
            int rowStart = row * uvRowStride;
            for (int col = 0; col < halfW; col++) {
                int idx = rowStart + col * uvPixelStride;
                nv21[pos++] = vBuf.get(idx);
                nv21[pos++] = uBuf.get(idx);
            }
        }

        ByteArrayOutputStream baos = new ByteArrayOutputStream(width * height / 6);
        YuvImage yuv = new YuvImage(nv21, ImageFormat.NV21, width, height, null);
        yuv.compressToJpeg(new Rect(0, 0, width, height), quality, baos);
        return baos.toByteArray();
    }
}
