package io.github.deskpulse.app;

import android.Manifest;
import android.app.Activity;
import android.app.AlertDialog;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.media.AudioManager;
import android.media.ToneGenerator;
import android.os.BatteryManager;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.os.VibrationEffect;
import android.os.Vibrator;
import android.provider.Settings;
import android.text.InputType;
import android.view.View;
import android.view.WindowManager;
import android.widget.EditText;
import android.widget.LinearLayout;
import android.widget.TextView;
import android.widget.Toast;
import java.io.BufferedReader;
import java.io.IOException;
import java.io.InputStreamReader;
import java.io.OutputStream;
import java.net.InetSocketAddress;
import java.net.Socket;
import java.util.ArrayList;
import java.util.List;
import org.json.JSONObject;

public class MainActivity extends Activity implements DashboardView.Actions {
    private static final int REQ_RECORD_AUDIO = 101;
    private static final int REQ_CAMERA = 102;

    private ConnectionConfig config;
    private DashboardView view;
    private AudioBridge audio;
    private CameraBridge camera;

    private volatile boolean active = false;
    private volatile Socket statusSocket;
    private volatile String activeHost = "";
    private volatile int activePort = ConnectionConfig.DEFAULT_PORT;
    private Thread connectorThread;
    private int currentLight = 1;
    private int currentFont = 0;
    private int currentSkin = 0;
    private int currentPage = 0;
    private String cameraFacing = "front";

    @Override
    protected void onCreate(Bundle savedInstanceState) {
        super.onCreate(savedInstanceState);
        config = new ConnectionConfig(this);
        ingestIntent(getIntent());

        getWindow().addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON);
        WindowManager.LayoutParams lp = getWindow().getAttributes();
        lp.layoutInDisplayCutoutMode = WindowManager.LayoutParams.LAYOUT_IN_DISPLAY_CUTOUT_MODE_ALWAYS;
        getWindow().setAttributes(lp);

        view = new DashboardView(this, this);
        setContentView(view);
        applyLight(config.getLightMode(), false);
        applyFont(config.getFontMode(), false);
        applySkin(config.getSkinMode(), false);

        audio = new AudioBridge(new AudioBridge.Listener() {
            @Override
            public void onStateChanged(boolean micOn, boolean speakerOn) {
                runOnUiThread(() -> view.setAudioState(micOn, speakerOn));
            }

            @Override
            public void onError(String message) {
                runOnUiThread(() -> Toast.makeText(MainActivity.this, message, Toast.LENGTH_SHORT).show());
            }
        });

        camera = new CameraBridge(this, new CameraBridge.Listener() {
            @Override
            public void onCameraStateChanged(boolean camActive, String facing) {
                cameraFacing = facing;
                runOnUiThread(() -> view.setCameraState(camActive, facing));
            }

            @Override
            public void onCameraError(String msg) {
                runOnUiThread(() -> Toast.makeText(MainActivity.this, msg, Toast.LENGTH_SHORT).show());
            }
        });
    }

    @Override
    protected void onNewIntent(Intent intent) {
        super.onNewIntent(intent);
        setIntent(intent);
        ingestIntent(intent);
        restartConnection();
    }

    private void ingestIntent(Intent intent) {
        if (intent == null) return;
        String session = intent.getStringExtra("session");
        int port = intent.getIntExtra("port", -1);
        if (session != null && !session.trim().isEmpty()) {
            config.saveAdbSession(session, port);
        }
    }

    @Override
    public void onWindowFocusChanged(boolean hasFocus) {
        super.onWindowFocusChanged(hasFocus);
        if (hasFocus) {
            enterImmersive();
        }
    }

    private void enterImmersive() {
        getWindow().getDecorView().setSystemUiVisibility(
                View.SYSTEM_UI_FLAG_IMMERSIVE_STICKY
                        | View.SYSTEM_UI_FLAG_FULLSCREEN
                        | View.SYSTEM_UI_FLAG_HIDE_NAVIGATION
                        | View.SYSTEM_UI_FLAG_LAYOUT_STABLE
                        | View.SYSTEM_UI_FLAG_LAYOUT_HIDE_NAVIGATION
                        | View.SYSTEM_UI_FLAG_LAYOUT_FULLSCREEN);
    }

    @Override
    protected void onStart() {
        super.onStart();
        startConnection();
    }

    @Override
    protected void onStop() {
        super.onStop();
        stopConnection();
        audio.stopAll();
        camera.stop();
    }

    private synchronized void startConnection() {
        if (active) return;
        active = true;
        connectorThread = new Thread(this::connectionLoop, "dp-status");
        connectorThread.start();
    }

    private synchronized void stopConnection() {
        active = false;
        closeQuietly(statusSocket);
        statusSocket = null;
        if (connectorThread != null) {
            connectorThread.interrupt();
            connectorThread = null;
        }
    }

    private void restartConnection() {
        stopConnection();
        startConnection();
    }

    private void connectionLoop() {
        while (active) {
            String token = config.getToken();
            int port = config.getPort();
            String lanHost = config.getLanHost();

            if (token.isEmpty()) {
                runOnUiThread(() -> view.setConnectionStatus(false, "尚未配对：请插 USB 自动配对，或点「连接设置」输入 Token"));
                sleepQuietly(1500);
                continue;
            }

            List<String> targets = new ArrayList<>();
            targets.add("127.0.0.1"); // USB / ADB reverse tunnel first
            if (!lanHost.isEmpty() && !"127.0.0.1".equals(lanHost)) {
                targets.add(lanHost);
            }

            boolean connectedOnce = false;
            for (String host : targets) {
                if (!active) break;
                runOnUiThread(() -> view.setConnectionStatus(false, "正在尝试连接 " + host + ":" + port + " ..."));
                try (Socket s = new Socket()) {
                    s.connect(new InetSocketAddress(host, port), 1800);
                    s.setTcpNoDelay(true);
                    s.setSoTimeout(5500);
                    OutputStream out = s.getOutputStream();
                    out.write((token + " status\n").getBytes("US-ASCII"));
                    out.flush();

                    int ack = s.getInputStream().read();
                    if (ack != '+') {
                        runOnUiThread(() -> view.setConnectionStatus(false, "Token 校验失败（请检查设置中的 Token）"));
                        continue;
                    }

                    statusSocket = s;
                    activeHost = host;
                    activePort = port;
                    connectedOnce = true;
                    sendPhoneReport(s);

                    BufferedReader reader = new BufferedReader(new InputStreamReader(s.getInputStream(), "UTF-8"));
                    long lastReport = System.currentTimeMillis();
                    while (active) {
                        String line = reader.readLine();
                        if (line == null) break;
                        JSONObject data = new JSONObject(line);
                        JSONObject cmd = data.optJSONObject("cmd");
                        if (cmd != null) {
                            if (!cmd.isNull("light")) {
                                int remoteLight = cmd.optInt("light", currentLight);
                                runOnUiThread(() -> applyLight(remoteLight, false));
                            }
                            if (!cmd.isNull("font")) {
                                int remoteFont = cmd.optInt("font", currentFont);
                                runOnUiThread(() -> applyFont(remoteFont, false));
                            }
                            if (!cmd.isNull("skin")) {
                                int remoteSkin = cmd.optInt("skin", currentSkin);
                                runOnUiThread(() -> applySkin(remoteSkin, false));
                            }
                            if (!cmd.isNull("page")) {
                                int remotePage = cmd.optInt("page", currentPage);
                                runOnUiThread(() -> {
                                    currentPage = remotePage;
                                    view.setPage(remotePage, false);
                                });
                            }
                            if (!cmd.isNull("cam_facing")) {
                                String f = cmd.optString("cam_facing", cameraFacing);
                                if ("front".equals(f) || "back".equals(f)) {
                                    cameraFacing = f;
                                }
                            }
                            if (!cmd.isNull("cam_on")) {
                                boolean wantOn = cmd.optBoolean("cam_on", false);
                                runOnUiThread(() -> setCameraRunning(wantOn));
                            }
                        }
                        runOnUiThread(() -> view.updateFrame(data));

                        long now = System.currentTimeMillis();
                        if (now - lastReport >= 5000) {
                            sendPhoneReport(s);
                            lastReport = now;
                        }
                    }
                } catch (Exception ignored) {
                } finally {
                    statusSocket = null;
                }
            }

            if (active) {
                String msg = connectedOnce
                        ? "连接已断开，正在自动重连..."
                        : ("未能连上电脑（端口 " + port + "），2 秒后重试...");
                runOnUiThread(() -> view.setConnectionStatus(false, msg));
                sleepQuietly(2000);
            }
        }
    }

    private void sendPhoneReport(Socket s) {
        if (s == null) return;
        try {
            BatteryManager bm = (BatteryManager) getSystemService(BATTERY_SERVICE);
            int bat = bm != null ? bm.getIntProperty(BatteryManager.BATTERY_PROPERTY_CAPACITY) : -1;
            JSONObject obj = new JSONObject();
            obj.put("bat", bat);
            obj.put("light", currentLight);
            obj.put("font", currentFont);
            obj.put("skin", currentSkin);
            obj.put("page", currentPage);
            OutputStream out = s.getOutputStream();
            out.write((obj.toString() + "\n").getBytes("UTF-8"));
            out.flush();
        } catch (Exception ignored) {
        }
    }

    private void applyLight(int index, boolean notifyDaemon) {
        if (index < 0 || index > 2) index = 1;
        currentLight = index;
        config.setLightMode(index);
        view.setLight(index);

        WindowManager.LayoutParams lp = getWindow().getAttributes();
        int level = Settings.System.getInt(getContentResolver(), Settings.System.SCREEN_BRIGHTNESS, 96);
        int auto = Settings.System.getInt(getContentResolver(), Settings.System.SCREEN_BRIGHTNESS_MODE, 0);
        lp.screenBrightness = (index == 0 || auto != 0)
                ? -1f
                : Math.min(level / 255f, index == 1 ? 0.22f : 0.055f);
        getWindow().setAttributes(lp);

        if (notifyDaemon) {
            Socket s = statusSocket;
            if (s != null) {
                new Thread(() -> sendPhoneReport(s)).start();
            }
        }
    }

    private void applyFont(int index, boolean notifyDaemon) {
        if (index < 0 || index > 2) index = 0;
        currentFont = index;
        config.setFontMode(index);
        view.setFontMode(index);

        if (notifyDaemon) {
            Socket s = statusSocket;
            if (s != null) {
                new Thread(() -> sendPhoneReport(s)).start();
            }
        }
    }

    private void applySkin(int index, boolean notifyDaemon) {
        if (index < 0 || index > 3) index = 0;
        currentSkin = index;
        config.setSkinMode(index);
        view.setSkinMode(index);

        if (notifyDaemon) {
            Socket s = statusSocket;
            if (s != null) {
                new Thread(() -> sendPhoneReport(s)).start();
            }
        }
    }

    @Override
    public void onCycleLight() {
        applyLight((currentLight + 1) % 3, true);
    }

    @Override
    public void onCycleFont() {
        applyFont((currentFont + 1) % 3, true);
    }

    @Override
    public void onCycleSkin() {
        applySkin((currentSkin + 1) % 4, true);
    }

    @Override
    public void onPageChanged(int page) {
        currentPage = page;
        Socket s = statusSocket;
        if (s != null) {
            new Thread(() -> sendPhoneReport(s)).start();
        }
    }

    @Override
    public void onDesktopAction(String action) {
        Socket s = statusSocket;
        if (s == null || action == null || action.isEmpty()) return;
        new Thread(() -> {
            try {
                JSONObject obj = new JSONObject();
                obj.put("action", action);
                OutputStream out = s.getOutputStream();
                out.write((obj.toString() + "\n").getBytes("UTF-8"));
                out.flush();
            } catch (Exception ignored) {
            }
        }).start();
    }

    @Override
    public void onNewNotification(int urgency, boolean soundEnabled) {
        if (!soundEnabled) return;
        // Stay silent in Night mode unless the notification is critical
        if (currentLight == 2 && urgency < 2) return;
        try {
            Vibrator vib = (Vibrator) getSystemService(VIBRATOR_SERVICE);
            if (vib != null && vib.hasVibrator()) {
                long ms = urgency >= 2 ? 90L : 42L;
                int amp = urgency >= 2 ? 185 : 95;
                vib.vibrate(VibrationEffect.createOneShot(ms, amp));
            }
        } catch (Exception ignored) {
        }
        try {
            int vol = urgency >= 2 ? 56 : 38;
            int tone = urgency >= 2 ? ToneGenerator.TONE_PROP_BEEP2 : ToneGenerator.TONE_PROP_BEEP;
            ToneGenerator tg = new ToneGenerator(AudioManager.STREAM_NOTIFICATION, vol);
            tg.startTone(tone, urgency >= 2 ? 160 : 90);
            new Handler(Looper.getMainLooper()).postDelayed(() -> {
                try {
                    tg.release();
                } catch (Exception ignored) {
                }
            }, 320);
        } catch (Exception ignored) {
        }
    }

    private void setCameraRunning(boolean on) {
        if (!on) {
            camera.stop();
            return;
        }
        if (checkSelfPermission(Manifest.permission.CAMERA) != PackageManager.PERMISSION_GRANTED) {
            requestPermissions(new String[]{Manifest.permission.CAMERA}, REQ_CAMERA);
            return;
        }
        camera.start(activeHost, activePort, config.getToken(), cameraFacing);
    }

    @Override
    public void onToggleCamera() {
        setCameraRunning(!camera.isActive());
    }

    @Override
    public void onSwitchCameraFacing() {
        cameraFacing = "front".equals(cameraFacing) ? "back" : "front";
        view.setCameraState(camera.isActive(), cameraFacing);
        if (camera.isActive()) {
            setCameraRunning(true);
        }
    }

    @Override
    public void onToggleMic() {
        if (checkSelfPermission(Manifest.permission.RECORD_AUDIO) != PackageManager.PERMISSION_GRANTED) {
            requestPermissions(new String[]{Manifest.permission.RECORD_AUDIO}, REQ_RECORD_AUDIO);
            return;
        }
        audio.toggle(true, activeHost, activePort, config.getToken());
    }

    @Override
    public void onToggleSpeaker() {
        audio.toggle(false, activeHost, activePort, config.getToken());
    }

    @Override
    public void onRequestPermissionsResult(int requestCode, String[] permissions, int[] grantResults) {
        if (requestCode == REQ_RECORD_AUDIO && grantResults.length > 0
                && grantResults[0] == PackageManager.PERMISSION_GRANTED && !audio.isMicOn()) {
            audio.toggle(true, activeHost, activePort, config.getToken());
        } else if (requestCode == REQ_CAMERA && grantResults.length > 0
                && grantResults[0] == PackageManager.PERMISSION_GRANTED && !camera.isActive()) {
            camera.start(activeHost, activePort, config.getToken(), cameraFacing);
        }
    }

    @Override
    public void onReconnectNow() {
        restartConnection();
    }

    @Override
    public void onOpenSettings() {
        LinearLayout box = new LinearLayout(this);
        box.setOrientation(LinearLayout.VERTICAL);
        int pad = (int) (20 * getResources().getDisplayMetrics().density);
        box.setPadding(pad, pad / 2, pad, pad / 2);

        TextView hint = new TextView(this);
        hint.setText("USB 模式会自动通过 ADB 注入 Token；Wi-Fi 局域网直连请填写电脑局域网 IP 和 Token（可在电脑 KDE 插件或 deskpulse status 中查看）：");
        box.addView(hint);

        EditText hostInput = new EditText(this);
        hostInput.setHint("电脑局域网 IP（例如 192.168.1.100，仅 USB 可留空）");
        hostInput.setText(config.getLanHost());
        hostInput.setSingleLine(true);
        box.addView(hostInput);

        EditText portInput = new EditText(this);
        portInput.setHint("端口（默认 15954）");
        portInput.setInputType(InputType.TYPE_CLASS_NUMBER);
        portInput.setText(String.valueOf(config.getPort()));
        portInput.setSingleLine(true);
        box.addView(portInput);

        EditText tokenInput = new EditText(this);
        tokenInput.setHint("32 位配对 Token");
        tokenInput.setText(config.getToken());
        tokenInput.setSingleLine(true);
        box.addView(tokenInput);

        new AlertDialog.Builder(this, android.R.style.Theme_DeviceDefault_Dialog_Alert)
                .setTitle("DeskPulse 连接设置")
                .setView(box)
                .setPositiveButton("保存并重连", (d, w) -> {
                    int port = ConnectionConfig.DEFAULT_PORT;
                    try {
                        port = Integer.parseInt(portInput.getText().toString().trim());
                    } catch (NumberFormatException ignored) {
                    }
                    config.saveConnection(
                            hostInput.getText().toString(),
                            port,
                            tokenInput.getText().toString());
                    restartConnection();
                    enterImmersive();
                })
                .setNegativeButton("取消", (d, w) -> enterImmersive())
                .setOnDismissListener(d -> enterImmersive())
                .show();
    }

    private static void closeQuietly(Socket s) {
        if (s != null) {
            try { s.close(); } catch (IOException ignored) {}
        }
    }

    private static void sleepQuietly(long ms) {
        try { Thread.sleep(ms); } catch (InterruptedException ignored) {}
    }
}
