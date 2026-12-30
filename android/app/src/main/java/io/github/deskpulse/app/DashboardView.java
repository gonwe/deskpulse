package io.github.deskpulse.app;

import android.content.Context;
import android.graphics.Canvas;
import android.graphics.Paint;
import android.graphics.Path;
import android.graphics.RectF;
import android.graphics.Typeface;
import android.icu.util.ChineseCalendar;
import android.os.BatteryManager;
import android.os.SystemClock;
import android.view.MotionEvent;
import android.view.View;
import java.text.SimpleDateFormat;
import java.util.Date;
import java.util.Locale;
import org.json.JSONArray;
import org.json.JSONObject;

public final class DashboardView extends View {
    public interface Actions {
        void onCycleLight();
        void onCycleFont();
        void onCycleSkin();
        void onPageChanged(int page);
        void onToggleCamera();
        void onSwitchCameraFacing();
        void onDesktopAction(String action);
        void onNewNotification(int urgency, boolean soundEnabled);
        void onToggleMic();
        void onToggleSpeaker();
        void onOpenSettings();
        void onReconnectNow();
    }

    private static final String[] LIGHT_NAMES = {"标准", "护眼", "夜间"};
    private static final String[] FONT_NAMES = {"默认", "EVA", "工控"};
    private static final String[] FONT_SHORT = {"默", "EVA", "工"};
    private static final String[] SKIN_NAMES = {"极简", "工控 HMI", "EVA NERV", "矩阵终端"};
    private static final String[] PAGE_NAMES = {"总览", "深度监控", "桌面中控"};

    // Compact bottom-bar icon pill geometry (right-aligned inside x=40..1150)
    private static final int BAR_Y = 499;
    private static final int BAR_H = 38;
    private static final int BTN_NOTIF_X = 622, BTN_NOTIF_W = 46;
    private static final int BTN_PAGE_X = 676, BTN_PAGE_W = 56;
    private static final int BTN_SKIN_X = 740, BTN_SKIN_W = 46;
    private static final int BTN_CONN_X = 794, BTN_CONN_W = 46;
    private static final int BTN_FONT_X = 848, BTN_FONT_W = 78;
    private static final int BTN_LIGHT_X = 934, BTN_LIGHT_W = 48;
    private static final int BTN_CAM_X = 990, BTN_CAM_W = 48;
    private static final int BTN_MIC_X = 1046, BTN_MIC_W = 48;
    private static final int BTN_SPK_X = 1102, BTN_SPK_W = 48;
    private static final int PAGE_COUNT = 3;
    private static final int[][] PALETTES = {
            // white, grey, line, orange, green, bg, face, red
            {0xfff4f3eb, 0xffa8b2b2, 0xff343b3d, 0xffff9a3c, 0xff62dfbf, 0xff101415, 0xff191f21, 0xffff694e},
            {0xfff6e9d4, 0xffe1d5c1, 0xff413c34, 0xfff6ad62, 0xffb5daa6, 0xff111210, 0xff1e1e1b, 0xffff8e70},
            {0xffc99c6e, 0xffaa8a69, 0xff36291e, 0xffd28a49, 0xffb4a36c, 0xff100d0a, 0xff1b1611, 0xffdf7351}
    };

    private final Actions actions;
    private final Paint p = new Paint(Paint.ANTI_ALIAS_FLAG | Paint.SUBPIXEL_TEXT_FLAG);
    private final Paint iconPaint = new Paint(Paint.ANTI_ALIAS_FLAG);
    private final RectF tmpRect = new RectF();
    private final Path tmpPath = new Path();
    private final Typeface clearText = Typeface.create(Typeface.SANS_SERIF, 600, false);
    private final Typeface condensedBold = Typeface.create("sans-serif-condensed", Typeface.BOLD);
    private final Typeface evaDisplay;
    private final Typeface evaMing;
    private final Typeface indDisplay;
    private final Typeface indMono;
    private final Typeface indCjk;
    private final int[][] hist = new int[4][60];
    private final int[] diskHist = new int[60];

    private int white, grey, line, orange, green, bg, face, red;
    private int light = 1;
    private int fontMode = 0;
    private int skinMode = 0;
    private int currentPage = 0;
    private int prevPage = 0;
    private long slideStartMs = 0L;
    private int slideDir = 1;
    private float touchDownX = 0f;
    private float touchDownY = 0f;
    private int pressedBtn = -1;

    // Auto page rotation state
    private boolean rotateEnabled = true;
    private int rotateIntervalMin = 30;
    private int rotateStaySec = 60;
    private long pageStateSinceMs = SystemClock.elapsedRealtime();
    private boolean autoShowingPage2 = false;
    private int autoRemainSec = 0;

    // Gentle OLED anti-burn-in pixel shift offsets (cycles every 5 minutes)
    private static final float[][] PIXEL_SHIFTS = {
            {0f, 0f}, {1.5f, 0f}, {1.5f, 1.5f}, {0f, 1.5f},
            {-1.5f, 1.5f}, {-1.5f, 0f}, {-1.5f, -1.5f}, {0f, -1.5f}
    };
    private boolean micOn = false;
    private boolean speakerOn = false;
    private boolean camOn = false;
    private String camFacing = "front";
    private boolean connected = false;
    private String statusMessage = "正在连接电脑...";
    private String toastText = "";
    private long toastUntilMs = 0L;

    private JSONObject frame;
    private JSONObject sys;
    private JSONObject wx;
    private JSONObject quota;
    private JSONObject media;
    private JSONObject camStatus;
    private JSONArray top;
    private JSONArray macros;

    // KDE Desktop Notification heads-up banner & history drawer state
    private JSONArray notifications;
    private JSONObject activeNotif;
    private long notifStartMs = 0L;
    private long notifUntilMs = 0L;
    private long lastSeenNotifId = -1L;
    private int unreadNotifCount = 0;
    private boolean notifDrawerOpen = false;
    private boolean notifSound = true;
    private int notifDisplaySec = 8;

    public DashboardView(Context context, Actions actions) {
        super(context);
        this.actions = actions;
        this.evaDisplay = loadAssetFont(context, "fonts/eva_display.ttf", condensedBold);
        this.evaMing = loadAssetFont(context, "fonts/eva_ming_sc.otf", Typeface.create(Typeface.SERIF, 900, false));
        this.indDisplay = loadAssetFont(context, "fonts/industrial_display.ttf", condensedBold);
        this.indMono = loadAssetFont(context, "fonts/industrial_mono.ttf", Typeface.MONOSPACE);
        this.indCjk = loadAssetFont(context, "fonts/industrial_sc.ttf", Typeface.create(Typeface.SANS_SERIF, 700, false));
        setLight(1);
    }

    private static Typeface loadAssetFont(Context ctx, String path, Typeface fallback) {
        try {
            return Typeface.createFromAsset(ctx.getAssets(), path);
        } catch (Exception ignored) {
            return fallback;
        }
    }

    public void setFontMode(int index) {
        if (index < 0 || index >= FONT_NAMES.length) index = 0;
        boolean changed = fontMode != index;
        fontMode = index;
        if (changed && frame != null) showHint("字体 · " + FONT_NAMES[index]);
        invalidate();
    }

    public void setSkinMode(int index) {
        if (index < 0 || index > 3) index = 0;
        boolean changed = skinMode != index;
        skinMode = index;
        applyPalette();
        if (changed && frame != null) showHint("皮肤 · " + SKIN_NAMES[index]);
        invalidate();
    }

    public void setPage(int page, boolean notify) {
        int next = (page >= 0 && page < PAGE_COUNT) ? page : 0;
        if (next != currentPage) {
            prevPage = currentPage;
            slideDir = (next > currentPage || (currentPage == PAGE_COUNT - 1 && next == 0)) ? 1 : -1;
            if (currentPage == 0 && next == PAGE_COUNT - 1) slideDir = -1;
            slideStartMs = SystemClock.elapsedRealtime();
            currentPage = next;
            autoShowingPage2 = false;
            pageStateSinceMs = SystemClock.elapsedRealtime();
            if (notify) actions.onPageChanged(currentPage);
            showHint("第 " + (currentPage + 1) + " 页 · " + PAGE_NAMES[currentPage]);
            invalidate();
        }
    }

    public void setLight(int index) {
        if (index < 0 || index >= PALETTES.length) index = 1;
        boolean changed = light != index;
        light = index;
        applyPalette();
        if (changed && frame != null) showHint("显示 · " + LIGHT_NAMES[index]);
        invalidate();
    }

    public void setCameraState(boolean active, String facing) {
        this.camOn = active;
        this.camFacing = "back".equals(facing) ? "back" : "front";
        showHint(active ? ("摄像头 · " + ("back".equals(camFacing) ? "后置开启" : "前置开启")) : "摄像头 · 已关闭");
        postInvalidate();
    }

    public void showHint(String msg) {
        this.toastText = msg == null ? "" : msg;
        this.toastUntilMs = SystemClock.elapsedRealtime() + 1400L;
        postInvalidate();
    }

    private void applyPalette() {
        int[] c = PALETTES[light];
        white = c[0];
        grey = c[1];
        line = c[2];
        orange = c[3];
        green = c[4];
        bg = c[5];
        face = c[6];
        red = c[7];

        // Skin-specific color accents (still softened cleanly in 夜间 mode)
        if (skinMode == 1 && light != 2) {
            // Industrial HMI steel-slate theme
            bg = 0xff0d1114;
            face = 0xff151c22;
            line = 0xff2a3843;
            orange = 0xfff5a524;
            green = 0xff4ad9a5;
        } else if (skinMode == 2 && light != 2) {
            // EVA NERV obsidian & amber/crimson console
            bg = 0xff0b0807;
            face = 0xff17110e;
            line = 0xff3b261d;
            orange = 0xffff911a;
            green = 0xff4ce699;
            red = 0xffff453a;
        } else if (skinMode == 3 && light != 2) {
            // Matrix phosphor terminal
            bg = 0xff070c0a;
            face = 0xff0f1915;
            line = 0xff1f3c30;
            white = 0xffdcf7ea;
            grey = 0xff82b8a0;
            orange = 0xff4dd6ff;
            green = 0xff3bf0a2;
        }
    }

    public void setAudioState(boolean mic, boolean speaker) {
        this.micOn = mic;
        this.speakerOn = speaker;
        postInvalidate();
    }

    public void setConnectionStatus(boolean connected, String msg) {
        this.connected = connected;
        this.statusMessage = msg == null ? "" : msg;
        postInvalidate();
    }

    public void updateFrame(JSONObject f) {
        this.frame = f;
        this.sys = f.optJSONObject("sys");
        this.wx = f.optJSONObject("wx");
        this.quota = f.optJSONObject("quota");
        this.media = f.optJSONObject("media");
        this.camStatus = f.optJSONObject("cam");
        this.top = sys != null ? sys.optJSONArray("top") : null;
        this.macros = f.optJSONArray("macros");
        this.connected = true;

        JSONObject nCfg = f.optJSONObject("notify_cfg");
        if (nCfg != null) {
            this.notifSound = nCfg.optBoolean("sound", true);
            this.notifDisplaySec = Math.max(3, Math.min(30, nCfg.optInt("display_sec", 8)));
        }
        JSONArray nArr = f.optJSONArray("notifications");
        this.notifications = nArr;
        if (nArr != null && nArr.length() > 0) {
            JSONObject newest = nArr.optJSONObject(0);
            if (newest != null) {
                long newestId = newest.optLong("id", 0L);
                long nowSec = System.currentTimeMillis() / 1000L;
                long ts = newest.optLong("ts", 0L);
                if (lastSeenNotifId < 0L) {
                    lastSeenNotifId = newestId;
                    // On fresh connect, only pop if the notification arrived in the last 6 seconds
                    if (newestId > 0L && ts > 0L && Math.abs(nowSec - ts) <= 6L) {
                        triggerNotificationBanner(newest, 1);
                    }
                } else if (newestId > lastSeenNotifId) {
                    int delta = 0;
                    for (int i = 0; i < nArr.length(); i++) {
                        JSONObject item = nArr.optJSONObject(i);
                        if (item != null && item.optLong("id", 0L) > lastSeenNotifId) {
                            delta++;
                        }
                    }
                    lastSeenNotifId = newestId;
                    triggerNotificationBanner(newest, Math.max(1, delta));
                }
            }
        } else {
            unreadNotifCount = 0;
            activeNotif = null;
            if (lastSeenNotifId < 0L) {
                lastSeenNotifId = 0L;
            }
        }

        JSONObject rot = f.optJSONObject("rotate");
        if (rot != null) {
            this.rotateEnabled = rot.optBoolean("enabled", true);
            this.rotateIntervalMin = Math.max(1, rot.optInt("interval_min", 30));
            this.rotateStaySec = Math.max(5, rot.optInt("stay_sec", 60));
        }
        tickAutoRotate();

        if (sys != null) {
            double ramTot = sys.optDouble("ram_total_gb", 1.0);
            int ramPct = ramTot > 0 ? (int) Math.round(100.0 * sys.optDouble("ram_used_gb", 0.0) / ramTot) : 0;
            int[] vals = {
                    (int) Math.round(sys.optDouble("cpu", 0)),
                    sys.isNull("gpu_util") ? 0 : (int) Math.round(sys.optDouble("gpu_util", 0)),
                    ramPct,
                    Math.max(0, (int) Math.round(sys.optDouble("net_down_bps", 0)))
            };
            for (int i = 0; i < 4; i++) {
                int[] h = hist[i];
                System.arraycopy(h, 1, h, 0, 59);
                h[59] = vals[i];
            }
            int diskIoTotal = Math.max(0, (int) Math.round(
                    sys.optDouble("disk_read_bps", 0) + sys.optDouble("disk_write_bps", 0)));
            System.arraycopy(diskHist, 1, diskHist, 0, 59);
            diskHist[59] = diskIoTotal;
        }
        invalidate();
    }

    private void rect(Canvas c, float x, float y, float w, float h, int col) {
        p.setColor(col);
        c.drawRect(x, y, x + w, y + h, p);
    }

    private static boolean hasCJK(String s) {
        if (s == null) return false;
        for (int i = 0; i < s.length(); i++) {
            if (s.charAt(i) >= 0x2E80) return true;
        }
        return false;
    }

    private void applyFont(float size, String text) {
        p.setTextScaleX(1.0f);
        p.setLetterSpacing(0f);
        p.setFakeBoldText(false);

        if (fontMode == 1) {
            // EVA / NERV MAGI style: Anton heavy condensed numerals + genuine Eva-Ming-SC Heavy (Matisse-squeezed)
            boolean cjk = hasCJK(text);
            if (size >= 30 && !cjk) {
                p.setTypeface(evaDisplay);
                p.setTextScaleX(0.92f);
                p.setLetterSpacing(-0.015f);
                p.setTextSize(size * 0.96f);
            } else {
                p.setTypeface(evaMing);
                p.setTextScaleX(cjk ? 0.80f : 0.86f);
                p.setLetterSpacing(-0.02f);
                p.setTextSize(size < 30 ? size + 1.5f : size);
            }
            return;
        }

        if (fontMode == 2) {
            // Industrial Control / HMI / SCADA style:
            // Chakra Petch Bold numerals + Share Tech Mono telemetry + ZCOOL QingKe HuangYou rectilinear Chinese
            boolean cjk = hasCJK(text);
            if (size >= 30 && !cjk) {
                p.setTypeface(indDisplay);
                p.setLetterSpacing(0.02f);
                p.setTextSize(size * 0.92f);
            } else if (!cjk) {
                p.setTypeface(indMono);
                p.setLetterSpacing(0.03f);
                p.setTextSize(size + 1.5f);
            } else {
                p.setTypeface(indCjk);
                p.setTextScaleX(0.97f);
                p.setLetterSpacing(0.025f);
                p.setTextSize(size <= 17 ? size + 2.8f : size + 2f);
            }
            return;
        }

        // Default style
        boolean small = light == 1 && size < 30;
        p.setTypeface(size >= 30 ? condensedBold : (small ? clearText : Typeface.MONOSPACE));
        p.setTextSize(small ? size + (size <= 17 ? 2 : 1) : size);
    }

    private void txt(Canvas c, String s, float x, float y, float size, int col) {
        txt(c, s, x, y, size, col, 999f);
    }

    private void txt(Canvas c, String s, float x, float y, float size, int col, float maxWidth) {
        applyFont(size, s);
        p.setColor(col);
        float w = p.measureText(s);
        if (w > maxWidth && maxWidth > 0) {
            p.setTextSize(p.getTextSize() * maxWidth / w);
        }
        c.drawText(s, x, y, p);
    }

    private void right(Canvas c, String s, float x, float y, float size, int col, float maxWidth) {
        p.setTextAlign(Paint.Align.RIGHT);
        txt(c, s, x, y, size, col, maxWidth);
        p.setTextAlign(Paint.Align.LEFT);
    }

    private static String fmt(String f, Object... args) {
        return String.format(Locale.US, f, args);
    }

    private static String rate(double n) {
        if (n < 0) return "—";
        if (n >= 1048576.0) return fmt("%.1f MB/s", n / 1048576.0);
        if (n >= 1024.0) return Math.round(n / 1024.0) + " KB/s";
        return Math.round(n) + " B/s";
    }

    private static String formatGB(double gb) {
        if (gb >= 1000.0) return fmt("%.2f TB", gb / 1024.0);
        if (gb >= 100.0) return Math.round(gb) + " GB";
        return fmt("%.1f GB", gb);
    }

    private static String val(int n, String unit) {
        return n < 0 ? "—" : (n + unit);
    }

    private static String wxDesc(int code) {
        if (code < 0) return "暂无天气";
        if (code == 0) return "晴";
        if (code <= 2) return "多云";
        if (code == 3) return "阴";
        if (code < 50) return "雾";
        if (code < 70) return "雨";
        if (code < 80) return "雪";
        if (code < 85) return "阵雨";
        if (code < 90) return "阵雪";
        return "雷雨";
    }

    private void tickAutoRotate() {
        long now = SystemClock.elapsedRealtime();
        if (!rotateEnabled) {
            autoShowingPage2 = false;
            autoRemainSec = 0;
            return;
        }
        long elapsed = now - pageStateSinceMs;
        if (currentPage == 0) {
            autoShowingPage2 = false;
            autoRemainSec = 0;
            if (elapsed >= rotateIntervalMin * 60_000L) {
                prevPage = 0;
                slideDir = 1;
                slideStartMs = now;
                currentPage = 1;
                autoShowingPage2 = true;
                pageStateSinceMs = now;
                autoRemainSec = rotateStaySec;
                actions.onPageChanged(currentPage);
            }
        } else if (autoShowingPage2) {
            long remainMs = rotateStaySec * 1000L - elapsed;
            if (remainMs <= 0) {
                prevPage = 1;
                slideDir = -1;
                slideStartMs = now;
                currentPage = 0;
                autoShowingPage2 = false;
                autoRemainSec = 0;
                pageStateSinceMs = now;
                actions.onPageChanged(currentPage);
            } else {
                autoRemainSec = (int) Math.ceil(remainMs / 1000.0);
            }
        }
    }

    private void drawSkinBackdrop(Canvas c) {
        c.drawColor(bg);
        if (skinMode == 1) {
            // Industrial HMI technical blueprint grid & crosshairs
            iconPaint.setStyle(Paint.Style.STROKE);
            iconPaint.setStrokeWidth(0.8f);
            iconPaint.setColor((line & 0x00FFFFFF) | 0x45000000);
            for (int gx = 20; gx < 1200; gx += 32) {
                c.drawLine(gx, 0, gx, 540, iconPaint);
            }
            for (int gy = 18; gy < 540; gy += 32) {
                c.drawLine(0, gy, 1200, gy, iconPaint);
            }
            iconPaint.setStrokeWidth(1.2f);
            iconPaint.setColor((orange & 0x00FFFFFF) | 0x38000000);
            for (int gx = 20; gx < 1200; gx += 128) {
                for (int gy = 18; gy < 540; gy += 128) {
                    c.drawLine(gx - 4, gy, gx + 4, gy, iconPaint);
                    c.drawLine(gx, gy - 4, gx, gy + 4, iconPaint);
                }
            }
        } else if (skinMode == 2) {
            // EVA NERV hexagonal A.T. Field honeycomb backdrop
            iconPaint.setStyle(Paint.Style.STROKE);
            iconPaint.setStrokeWidth(1.0f);
            iconPaint.setColor((orange & 0x00FFFFFF) | 0x22000000);
            float r = 26f;
            float dx = r * 1.5f;
            float dy = (float) (r * Math.sqrt(3.0));
            for (int col = -1; col * dx < 1240; col++) {
                float cx = col * dx;
                float yOff = (col & 1) == 0 ? 0f : dy / 2f;
                for (int row = -1; row * dy < 580; row++) {
                    float cy = row * dy + yOff;
                    tmpPath.reset();
                    for (int k = 0; k < 6; k++) {
                        double a = Math.PI / 3.0 * k;
                        float px = cx + r * (float) Math.cos(a);
                        float py = cy + r * (float) Math.sin(a);
                        if (k == 0) tmpPath.moveTo(px, py);
                        else tmpPath.lineTo(px, py);
                    }
                    tmpPath.close();
                    c.drawPath(tmpPath, iconPaint);
                }
            }
            // Subtle NERV top & bottom warning hairlines
            rect(c, 0, 0, 1200, 3, orange);
            rect(c, 0, 537, 1200, 3, (red & 0x00FFFFFF) | 0xAA000000);
        } else if (skinMode == 3) {
            // Matrix CRT horizontal scanlines
            iconPaint.setStyle(Paint.Style.STROKE);
            iconPaint.setStrokeWidth(1f);
            iconPaint.setColor((green & 0x00FFFFFF) | 0x18000000);
            for (int gy = 0; gy < 540; gy += 4) {
                c.drawLine(0, gy, 1200, gy, iconPaint);
            }
        }
    }

    private void card(Canvas c, int x, int y, int h, int col) {
        cardW(c, x, y, 270, h, col);
    }

    private void cardW(Canvas c, int x, int y, int w, int h, int col) {
        if (skinMode == 1) {
            // Industrial HMI: 45-degree chamfered corner plate + technical border + corner ticks
            float cut = 11f;
            tmpPath.reset();
            tmpPath.moveTo(x, y);
            tmpPath.lineTo(x + w - cut, y);
            tmpPath.lineTo(x + w, y + cut);
            tmpPath.lineTo(x + w, y + h);
            tmpPath.lineTo(x + cut, y + h);
            tmpPath.lineTo(x, y + h - cut);
            tmpPath.close();
            iconPaint.setStyle(Paint.Style.FILL);
            iconPaint.setColor(face);
            c.drawPath(tmpPath, iconPaint);

            iconPaint.setStyle(Paint.Style.STROKE);
            iconPaint.setStrokeWidth(1.3f);
            iconPaint.setColor(line);
            c.drawPath(tmpPath, iconPaint);

            // Top-left accent bar + bright corner bracket
            rect(c, x, y, 44, 3, col);
            iconPaint.setColor(col);
            iconPaint.setStrokeWidth(1.8f);
            c.drawLine(x, y + 12, x, y, iconPaint);
            c.drawLine(x + w - 12, y + h, x + w, y + h, iconPaint);
            c.drawLine(x + w, y + h - 12, x + w, y + h, iconPaint);
            return;
        }
        if (skinMode == 2) {
            // EVA NERV: sharp console box + hazard stripe accent header
            rect(c, x, y, w, h, face);
            iconPaint.setStyle(Paint.Style.STROKE);
            iconPaint.setStrokeWidth(1.3f);
            iconPaint.setColor((col & 0x00FFFFFF) | 0x70000000);
            c.drawRect(x + 0.5f, y + 0.5f, x + w - 0.5f, y + h - 0.5f, iconPaint);

            // Hazard diagonal stripe accent on top bar
            rect(c, x, y, 54, 4, col);
            iconPaint.setStrokeWidth(2f);
            iconPaint.setColor(bg);
            for (int sx = x + 6; sx < x + 52; sx += 9) {
                c.drawLine(sx, y + 4, sx + 4, y, iconPaint);
            }
            // Corner notches
            rect(c, x + w - 10, y, 10, 2, col);
            rect(c, x, y + h - 2, 10, 2, col);
            return;
        }
        if (skinMode == 3) {
            // Matrix terminal: dark translucent frame + glowing phosphor bracket corners
            rect(c, x, y, w, h, face);
            iconPaint.setStyle(Paint.Style.STROKE);
            iconPaint.setStrokeWidth(1f);
            iconPaint.setColor(line);
            c.drawRect(x + 0.5f, y + 0.5f, x + w - 0.5f, y + h - 0.5f, iconPaint);
            iconPaint.setStrokeWidth(2f);
            iconPaint.setColor(col);
            float b = 10f;
            c.drawLine(x, y, x + b, y, iconPaint);
            c.drawLine(x, y, x, y + b, iconPaint);
            c.drawLine(x + w - b, y, x + w, y, iconPaint);
            c.drawLine(x + w, y, x + w, y + b, iconPaint);
            c.drawLine(x, y + h, x + b, y + h, iconPaint);
            c.drawLine(x, y + h - b, x, y + h, iconPaint);
            c.drawLine(x + w - b, y + h, x + w, y + h, iconPaint);
            c.drawLine(x + w, y + h - b, x + w, y + h, iconPaint);
            return;
        }

        // Skin 0: Minimal classic
        rect(c, x, y, w, h, face);
        rect(c, x, y, 38, 3, col);
    }

    private static String formatMB(double mb) {
        if (mb >= 1024.0) return fmt("%.1f GB", mb / 1024.0);
        return Math.round(mb) + " MB";
    }

    private int batteryPercent() {
        BatteryManager bm = (BatteryManager) getContext().getSystemService(Context.BATTERY_SERVICE);
        if (bm == null) return -1;
        return bm.getIntProperty(BatteryManager.BATTERY_PROPERTY_CAPACITY);
    }

    @Override
    protected void onDraw(Canvas c) {
        c.save();
        c.scale(getWidth() / 1200f, getHeight() / 540f);
        drawSkinBackdrop(c);

        // Subtle anti-burn-in pixel shift (rotates every 5 minutes)
        int shiftIdx = (int) ((SystemClock.elapsedRealtime() / 300_000L) % PIXEL_SHIFTS.length);
        c.translate(PIXEL_SHIFTS[shiftIdx][0], PIXEL_SHIFTS[shiftIdx][1]);

        if (frame == null || sys == null) {
            drawWaitingScreen(c);
            c.restore();
            return;
        }

        // Smooth 180ms cubic-out horizontal slide transition between pages
        long animElapsed = SystemClock.elapsedRealtime() - slideStartMs;
        boolean animating = slideStartMs > 0 && animElapsed < 180L;
        if (animating) {
            float t = animElapsed / 180f;
            float ease = 1f - (1f - t) * (1f - t) * (1f - t);
            float offsetOut = -slideDir * 1200f * ease;
            float offsetIn = slideDir * 1200f * (1f - ease);

            c.save();
            c.clipRect(0, 0, 1200, 496);
            c.save();
            c.translate(offsetOut, 0);
            drawPageContent(c, prevPage);
            c.restore();
            c.save();
            c.translate(offsetIn, 0);
            drawPageContent(c, currentPage);
            c.restore();
            c.restore();
            postInvalidateOnAnimation();
        } else {
            drawPageContent(c, currentPage);
        }

        drawBottomBar(c);
        if (notifDrawerOpen) {
            drawNotificationDrawer(c);
        }
        drawNotificationBanner(c);
        drawFloatingToast(c);
        c.restore();
    }

    private void triggerNotificationBanner(JSONObject item, int newCount) {
        if (item == null) return;
        if (!notifDrawerOpen) {
            unreadNotifCount = Math.min(99, unreadNotifCount + newCount);
            activeNotif = item;
            notifStartMs = SystemClock.elapsedRealtime();
            notifUntilMs = notifStartMs + notifDisplaySec * 1000L;
        }
        int urgency = item.optInt("urgency", 1);
        actions.onNewNotification(urgency, notifSound);
    }

    private String formatNotifTime(long tsSec) {
        if (tsSec <= 0L) return "";
        return new SimpleDateFormat("HH:mm", Locale.US).format(new Date(tsSec * 1000L));
    }

    private String ellipsizeText(String s, float maxWidth, float size) {
        if (s == null || s.isEmpty()) return "";
        applyFont(size, s);
        if (p.measureText(s) <= maxWidth) return s;
        int lo = 0, hi = s.length();
        while (lo < hi) {
            int mid = (lo + hi + 1) / 2;
            if (p.measureText(s.substring(0, mid) + "…") <= maxWidth) lo = mid;
            else hi = mid - 1;
        }
        return s.substring(0, Math.max(1, lo)) + "…";
    }

    private String[] wrapTwoLines(String s, float maxWidth, float size) {
        if (s == null || s.isEmpty()) return new String[]{"", ""};
        applyFont(size, s);
        if (p.measureText(s) <= maxWidth) return new String[]{s, ""};
        int lo = 0, hi = s.length();
        while (lo < hi) {
            int mid = (lo + hi + 1) / 2;
            if (p.measureText(s.substring(0, mid)) <= maxWidth) lo = mid;
            else hi = mid - 1;
        }
        int split = Math.max(1, lo);
        String line1 = s.substring(0, split).trim();
        String rest = s.substring(split).trim();
        String line2 = ellipsizeText(rest, maxWidth, size);
        return new String[]{line1, line2};
    }

    private void drawBellIcon(Canvas c, float cx, float cy, float scale, int col) {
        iconPaint.setStyle(Paint.Style.STROKE);
        iconPaint.setStrokeWidth(1.9f * scale);
        iconPaint.setStrokeCap(Paint.Cap.ROUND);
        iconPaint.setStrokeJoin(Paint.Join.ROUND);
        iconPaint.setColor(col);

        tmpPath.reset();
        tmpPath.moveTo(cx - 6.5f * scale, cy + 4.5f * scale);
        tmpPath.lineTo(cx - 5.2f * scale, cy - 1.5f * scale);
        tmpPath.quadTo(cx - 4.8f * scale, cy - 7.5f * scale, cx, cy - 7.5f * scale);
        tmpPath.quadTo(cx + 4.8f * scale, cy - 7.5f * scale, cx + 5.2f * scale, cy - 1.5f * scale);
        tmpPath.lineTo(cx + 6.5f * scale, cy + 4.5f * scale);
        tmpPath.close();
        c.drawPath(tmpPath, iconPaint);

        c.drawLine(cx - 7.8f * scale, cy + 4.5f * scale, cx + 7.8f * scale, cy + 4.5f * scale, iconPaint);
        iconPaint.setStyle(Paint.Style.FILL);
        c.drawCircle(cx, cy + 7.4f * scale, 1.8f * scale, iconPaint);
        c.drawCircle(cx, cy - 8.7f * scale, 1.3f * scale, iconPaint);
    }

    private void drawNotificationBanner(Canvas c) {
        if (activeNotif == null) return;
        long now = SystemClock.elapsedRealtime();
        if (now >= notifUntilMs) {
            activeNotif = null;
            return;
        }
        long elapsed = now - notifStartMs;
        long remain = notifUntilMs - now;
        long total = Math.max(1000L, notifUntilMs - notifStartMs);

        float anim = 1f;
        if (elapsed < 220L) {
            float t = elapsed / 220f;
            anim = 1f - (1f - t) * (1f - t) * (1f - t);
        } else if (remain < 220L) {
            float t = remain / 220f;
            anim = t * t;
        }

        int bx = 180;
        int bw = 840;
        int bh = 104;
        float byF = -114f + (130f * anim); // rests at y=16
        int by = Math.round(byF);

        int urgency = activeNotif.optInt("urgency", 1);
        int accent = urgency >= 2 ? red : (urgency == 0 ? green : orange);

        // Subtle elevation backdrop shadow
        tmpRect.set(bx - 4, by - 2, bx + bw + 4, by + bh + 8);
        iconPaint.setStyle(Paint.Style.FILL);
        iconPaint.setColor(0xB8000000);
        c.drawRoundRect(tmpRect, 10f, 10f, iconPaint);

        // Card styled with the active skin
        cardW(c, bx, by, bw, bh, accent);
        rect(c, bx, by, 6, bh, accent);

        // Icon badge on left
        iconPaint.setStyle(Paint.Style.FILL);
        iconPaint.setColor((accent & 0x00FFFFFF) | 0x26000000);
        c.drawCircle(bx + 38f, by + 51f, 20f, iconPaint);
        drawBellIcon(c, bx + 38f, by + 51f, 1.15f, accent);

        String app = activeNotif.optString("app", "KDE 桌面");
        String summary = activeNotif.optString("summary", "");
        String body = activeNotif.optString("body", "");
        String timeStr = formatNotifTime(activeNotif.optLong("ts", 0L));

        // App tag pill
        applyFont(13, app);
        float appW = Math.min(150f, p.measureText(app) + 18f);
        tmpRect.set(bx + 70f, by + 15f, bx + 70f + appW, by + 37f);
        iconPaint.setStyle(Paint.Style.FILL);
        iconPaint.setColor((accent & 0x00FFFFFF) | 0x30000000);
        c.drawRoundRect(tmpRect, 5f, 5f, iconPaint);
        txt(c, app, bx + 79f, by + 31f, 13, accent, appW - 14f);

        // Title next to app pill
        float titleX = bx + 70f + appW + 12f;
        float titleMaxW = (bx + bw - 110f) - titleX;
        txt(c, ellipsizeText(summary, Math.max(80f, titleMaxW), 20), titleX, by + 33f, 20, white, Math.max(80f, titleMaxW));

        // Right-aligned timestamp & dismiss symbol
        right(c, timeStr + "  ✕", bx + bw - 18f, by + 32f, 14, grey, 92f);

        // Body lines (up to 2 lines)
        if (!body.isEmpty()) {
            String[] lines = wrapTwoLines(body, bw - 96f, 16);
            txt(c, lines[0], bx + 70f, by + 63f, 16, white, bw - 96f);
            if (!lines[1].isEmpty()) {
                txt(c, lines[1], bx + 70f, by + 87f, 15, grey, bw - 96f);
            }
        } else {
            txt(c, "点击查看通知记录 · 轻触右上角关闭", bx + 70f, by + 66f, 14, grey, bw - 96f);
        }

        // Countdown progress bar along bottom edge
        float frac = Math.max(0f, Math.min(1f, remain / (float) total));
        rect(c, bx + 6, by + bh - 3, (bw - 6) * frac, 3, accent);

        postInvalidateDelayed(30);
    }

    private void drawNotificationDrawer(Canvas c) {
        rect(c, 0, 0, 1200, 496, 0xCC000000);
        int dx = 140, dy = 26, dw = 920, dh = 454;
        cardW(c, dx, dy, dw, dh, orange);

        drawBellIcon(c, dx + 34f, dy + 34f, 1.1f, orange);
        int count = notifications != null ? notifications.length() : 0;
        txt(c, "KDE 桌面通知记录", dx + 56, dy + 42, 22, white, 260);
        txt(c, count > 0 ? ("最近 " + count + " 条") : "暂无记录", dx + 266, dy + 41, 15, grey, 120);

        // Clear & Close buttons
        drawDeckTile(c, dx + dw - 196, dy + 16, 84, 36, "清空", "", orange, false);
        drawDeckTile(c, dx + dw - 102, dy + 16, 84, 36, "关闭", "", 0, false);

        rect(c, dx + 20, dy + 64, dw - 40, 1, line);

        if (notifications == null || notifications.length() == 0) {
            p.setTextAlign(Paint.Align.CENTER);
            txt(c, "暂无桌面通知", dx + dw / 2f, dy + 232, 24, grey, 400);
            txt(c, "当电脑 KDE 弹出微信、邮件或系统通知时，会自动同步并弹出提醒",
                    dx + dw / 2f, dy + 268, 16, grey, 640);
            p.setTextAlign(Paint.Align.LEFT);
            return;
        }

        int show = Math.min(5, notifications.length());
        for (int i = 0; i < show; i++) {
            JSONObject item = notifications.optJSONObject(i);
            if (item == null) continue;
            int ry = dy + 78 + i * 73;
            int urgency = item.optInt("urgency", 1);
            int accent = urgency >= 2 ? red : (urgency == 0 ? green : orange);

            tmpRect.set(dx + 22, ry, dx + dw - 22, ry + 64);
            iconPaint.setStyle(Paint.Style.FILL);
            iconPaint.setColor((bg & 0x00FFFFFF) | 0xD8000000);
            c.drawRoundRect(tmpRect, 7f, 7f, iconPaint);
            rect(c, dx + 22, ry + 8, 4, 48, accent);

            String app = item.optString("app", "桌面");
            String summary = item.optString("summary", "");
            String body = item.optString("body", "");
            String timeStr = formatNotifTime(item.optLong("ts", 0L));

            txt(c, "[" + app + "]  " + ellipsizeText(summary, 620f, 18), dx + 38, ry + 27, 18, white, 760);
            right(c, timeStr, dx + dw - 36, ry + 26, 14, grey, 70);
            if (!body.isEmpty()) {
                txt(c, ellipsizeText(body, 820f, 15), dx + 38, ry + 52, 15, grey, 824);
            }
        }
    }

    private void drawPageContent(Canvas c, int page) {
        if (page == 0) {
            drawClock(c);
            drawMiddle(c);
            drawProcesses(c);
            drawStats(c);
        } else if (page == 1) {
            drawPage2(c);
        } else {
            drawPage3(c);
        }
    }

    private int pulseAlertColor(int baseCol, boolean alert) {
        if (!alert) return baseCol;
        double wave = 0.55 + 0.45 * Math.sin(SystemClock.elapsedRealtime() / 280.0);
        int alpha = Math.max(120, Math.min(255, (int) (255 * wave)));
        return (baseCol & 0x00FFFFFF) | (alpha << 24);
    }

    private void drawFloatingToast(Canvas c) {
        long now = SystemClock.elapsedRealtime();
        if (toastText.isEmpty() || now >= toastUntilMs) return;
        long remain = toastUntilMs - now;
        int alpha = remain < 300 ? (int) (255 * remain / 300f) : 245;

        applyFont(16, toastText);
        float tw = p.measureText(toastText);
        float bw = tw + 36f;
        float bx = (1200f - bw) / 2f;
        float by = 452f;
        tmpRect.set(bx, by, bx + bw, by + 34f);

        iconPaint.setStyle(Paint.Style.FILL);
        iconPaint.setColor((bg & 0x00FFFFFF) | (Math.min(230, alpha) << 24));
        c.drawRoundRect(tmpRect, 17f, 17f, iconPaint);

        iconPaint.setStyle(Paint.Style.STROKE);
        iconPaint.setStrokeWidth(1.5f);
        iconPaint.setColor((orange & 0x00FFFFFF) | (alpha << 24));
        c.drawRoundRect(tmpRect, 17f, 17f, iconPaint);

        p.setColor((white & 0x00FFFFFF) | (alpha << 24));
        c.drawText(toastText, bx + 18f, by + 23f, p);
        postInvalidateDelayed(35);
    }

    private void drawWaitingScreen(Canvas c) {
        Date now = new Date();
        for (int i = 0; i < 4; i++) rect(c, 48 + 7 * i, 29, 4, 18, orange);
        txt(c, "DESKPULSE", 86, 45, 18, white);
        int bat = batteryPercent();
        txt(c, "OFFLINE" + (bat >= 0 ? (" · " + bat + "%") : ""), 240, 45, 17, orange);

        txt(c, fmt("%tH:%<tM", now), 48, 220, 151, white);
        txt(c, fmt("%tS", now), 402, 161, 55, orange);
        txt(c, new SimpleDateFormat("MM月dd日 EEEE", Locale.CHINA).format(now), 54, 270, 26, grey);

        // Connection status card on right
        rect(c, 600, 96, 550, 260, face);
        rect(c, 600, 96, 56, 4, orange);
        txt(c, "等待连接电脑端服务", 632, 152, 26, white);
        txt(c, statusMessage, 632, 198, 17, grey, 490);
        txt(c, "USB 接入后自动配对，或点击下方「连接设置」填写局域网 IP 与 Token", 632, 236, 15, grey, 490);

        // Two interactive buttons inside waiting card
        rect(c, 632, 278, 220, 48, orange);
        txt(c, "连接设置", 704, 309, 19, bg);

        rect(c, 876, 278, 220, 48, line);
        txt(c, "立即重连", 948, 309, 19, white);

        // Bottom icon buttons still work offline
        drawSettingsIconButton(c, BTN_CONN_X, BTN_CONN_W);
        drawFontIconButton(c, BTN_FONT_X, BTN_FONT_W);
        drawLightIconButton(c, BTN_LIGHT_X, BTN_LIGHT_W);
    }

    private static final String[] LUNAR_MONTHS = {"正", "二", "三", "四", "五", "六", "七", "八", "九", "十", "冬", "腊"};
    private static final String[] LUNAR_NUMS = {"一", "二", "三", "四", "五", "六", "七", "八", "九", "十"};

    private static String lunarDate(Date now) {
        try {
            ChineseCalendar cc = new ChineseCalendar();
            cc.setTime(now);
            int m = cc.get(ChineseCalendar.MONTH);
            boolean leap = cc.get(ChineseCalendar.IS_LEAP_MONTH) != 0;
            int d = cc.get(ChineseCalendar.DAY_OF_MONTH);
            String mStr = (leap ? "闰" : "") + LUNAR_MONTHS[Math.max(0, Math.min(11, m))] + "月";
            String dStr;
            if (d <= 10) {
                dStr = "初" + LUNAR_NUMS[d - 1];
            } else if (d < 20) {
                dStr = "十" + LUNAR_NUMS[d - 11];
            } else if (d == 20) {
                dStr = "二十";
            } else if (d < 30) {
                dStr = "廿" + LUNAR_NUMS[d - 21];
            } else {
                dStr = "三十";
            }
            return mStr + dStr;
        } catch (Exception ignored) {
            return "";
        }
    }

    private void drawClock(Canvas c) {
        Date now = new Date();
        int bat = batteryPercent();
        for (int i = 0; i < 4; i++) rect(c, 48 + 7 * i, 29, 4, 18, orange);
        String host = sys.optString("host", "DESKPULSE").toUpperCase(Locale.ROOT);
        txt(c, host, 86, 45, 18, white, 146);

        String routeLabel = connected ? frame.optString("route", "USB") : "重连中";
        int routeCol = connected ? green : orange;
        txt(c, routeLabel + (bat >= 0 ? (" · " + bat + "%") : ""), 240, 45, 17, routeCol, 130);

        if (quota != null && quota.optBoolean("enabled", false)) {
            JSONObject q1 = quota.optJSONObject("primary");
            JSONObject q2 = quota.optJSONObject("secondary");
            StringBuilder sb = new StringBuilder();
            if (q1 != null) {
                sb.append(q1.optString("label", "Q1")).append(" 余 ").append(val(q1.optInt("remaining", -1), "%"));
            }
            if (q2 != null) {
                if (sb.length() > 0) sb.append("  ");
                sb.append(q2.optString("label", "Q2")).append(" ").append(val(q2.optInt("remaining", -1), "%"));
            }
            if (sb.length() > 0) {
                right(c, sb.toString(), 579, 45, 16, grey, 210);
            }
        }

        String hm = fmt("%tH:%<tM", now);
        txt(c, hm, 39, 176, 136, white, 302);
        float hmEnd = 39f + p.measureText(hm);
        float secX = Math.max(296f, Math.min(354f, hmEnd + 12f));
        txt(c, fmt("%tS", now), secX, 120, 46, orange, 52);

        String dateStr = new SimpleDateFormat("MM月dd日 EEEE", Locale.CHINA).format(now);
        String lunar = lunarDate(now);
        txt(c, dateStr, 48, 222, 23, white, 235);
        if (!lunar.isEmpty()) {
            float lunarX = 48f + p.measureText(dateStr) + 14f;
            txt(c, lunar, lunarX, 222, 19, grey, Math.max(60f, 404f - lunarX));
        }

        // Subtle vertical divider between Clock and Weather block
        rect(c, 416, 78, 1, 148, line);

        // Weather block occupying the open space to the right of Clock (x=428..577)
        if (wx == null || wx.optInt("code", -1) < 0) {
            right(c, "等待天气", 577, 145, 19, grey, 145);
            right(c, "数据更新", 577, 175, 16, grey, 145);
        } else {
            int wcode = wx.optInt("code", -1);
            drawWeatherIcon(c, 460f, 114f, wcode);
            right(c, wx.optInt("temp") + "°", 577, 134, 52, white, 88);
            right(c, wxDesc(wcode) + " · " + wx.optString("city", ""), 577, 178, 22, white, 148);
            right(c, "↑" + wx.optInt("high") + "°  ↓" + wx.optInt("low") + "°", 577, 218, 19, grey, 148);
        }

        // Dedicated Air Quality card (matches active skin styling cleanly!)
        int aqi = wx != null ? wx.optInt("aqi", -1) : -1;
        int aqiCol = aqi < 0 ? grey : aqi > 80 ? red : aqi > 40 ? orange : green;
        String aqiDesc = aqi < 0 ? "等待更新" : aqi <= 20 ? "优" : aqi <= 40 ? "良" : aqi <= 60 ? "中等" : aqi <= 80 ? "较差" : aqi <= 100 ? "很差" : "极差";

        cardW(c, 40, 246, 537, 86, pulseAlertColor(aqiCol, aqi > 100));
        txt(c, "空气质量", 56, 278, 16, white, 88);
        txt(c, "EU AQI", 56, 309, 14, grey, 88);

        txt(c, val(aqi, ""), 156, 311, 44, aqiCol, 70);
        txt(c, aqiDesc, 228, 307, 20, aqiCol, 82);

        int pm25 = wx != null ? wx.optInt("pm25", -1) : -1;
        int pm10 = wx != null ? wx.optInt("pm10", -1) : -1;
        int o3 = wx != null ? wx.optInt("o3", -1) : -1;

        right(c, "PM2.5", 388, 278, 14, grey, 72);
        right(c, val(pm25, ""), 388, 311, 22, white, 72);

        right(c, "PM10", 476, 278, 14, grey, 72);
        right(c, val(pm10, ""), 476, 311, 22, white, 72);

        right(c, "O₃", 560, 278, 14, grey, 72);
        right(c, val(o3, ""), 560, 311, 22, white, 72);
    }

    private void drawCloudShape(Canvas c, float cx, float cy, float scale, int col) {
        iconPaint.setStyle(Paint.Style.FILL);
        iconPaint.setColor(col);
        c.drawCircle(cx - 8f * scale, cy + 2f * scale, 7.5f * scale, iconPaint);
        c.drawCircle(cx + 1f * scale, cy - 3.5f * scale, 9.5f * scale, iconPaint);
        c.drawCircle(cx + 10.5f * scale, cy + 2f * scale, 7f * scale, iconPaint);
        tmpRect.set(cx - 9f * scale, cy + 1f * scale, cx + 11f * scale, cy + 9.5f * scale);
        c.drawRoundRect(tmpRect, 4f * scale, 4f * scale, iconPaint);
    }

    private void drawWeatherIcon(Canvas c, float cx, float cy, int code) {
        iconPaint.setStrokeCap(Paint.Cap.ROUND);
        if (code == 0) {
            // Clear / Sunny
            iconPaint.setStyle(Paint.Style.FILL);
            iconPaint.setColor(orange);
            c.drawCircle(cx, cy, 9.5f, iconPaint);
            iconPaint.setStyle(Paint.Style.STROKE);
            iconPaint.setStrokeWidth(2.6f);
            for (int i = 0; i < 8; i++) {
                double a = i * Math.PI / 4.0;
                c.drawLine(cx + (float) Math.cos(a) * 13.5f, cy + (float) Math.sin(a) * 13.5f,
                        cx + (float) Math.cos(a) * 18.5f, cy + (float) Math.sin(a) * 18.5f, iconPaint);
            }
            return;
        }
        if (code <= 2) {
            // Partly cloudy: warm sun behind cloud
            float sx = cx + 9f, sy = cy - 8f;
            iconPaint.setStyle(Paint.Style.FILL);
            iconPaint.setColor(orange);
            c.drawCircle(sx, sy, 7.2f, iconPaint);
            iconPaint.setStyle(Paint.Style.STROKE);
            iconPaint.setStrokeWidth(2.2f);
            for (int i = 0; i < 6; i++) {
                double a = -Math.PI * 0.75 + i * Math.PI / 3.0;
                c.drawLine(sx + (float) Math.cos(a) * 10.2f, sy + (float) Math.sin(a) * 10.2f,
                        sx + (float) Math.cos(a) * 13.5f, sy + (float) Math.sin(a) * 13.5f, iconPaint);
            }
            drawCloudShape(c, cx - 3f, cy + 4f, 1.08f, white);
            return;
        }
        if (code == 3) {
            // Overcast: layered clouds
            drawCloudShape(c, cx + 6f, cy - 6f, 0.85f, grey);
            drawCloudShape(c, cx - 3f, cy + 4f, 1.15f, white);
            return;
        }
        if (code < 50) {
            // Fog / Mist
            drawCloudShape(c, cx, cy - 5f, 1.0f, grey);
            iconPaint.setStyle(Paint.Style.STROKE);
            iconPaint.setStrokeWidth(2.4f);
            iconPaint.setColor(white);
            c.drawLine(cx - 15f, cy + 10f, cx + 15f, cy + 10f, iconPaint);
            c.drawLine(cx - 11f, cy + 15.5f, cx + 12f, cy + 15.5f, iconPaint);
            return;
        }
        if (code < 70 || (code >= 80 && code < 85)) {
            // Rain / Showers
            drawCloudShape(c, cx, cy - 6f, 1.05f, white);
            iconPaint.setStyle(Paint.Style.STROKE);
            iconPaint.setStrokeWidth(2.5f);
            iconPaint.setColor(green);
            c.drawLine(cx - 8f, cy + 9f, cx - 11f, cy + 16.5f, iconPaint);
            c.drawLine(cx + 0f, cy + 9f, cx - 3f, cy + 16.5f, iconPaint);
            c.drawLine(cx + 8f, cy + 9f, cx + 5f, cy + 16.5f, iconPaint);
            return;
        }
        if (code < 80 || (code >= 85 && code < 90)) {
            // Snow
            drawCloudShape(c, cx, cy - 6f, 1.05f, white);
            iconPaint.setStyle(Paint.Style.FILL);
            iconPaint.setColor(white);
            c.drawCircle(cx - 9f, cy + 12f, 2.3f, iconPaint);
            c.drawCircle(cx, cy + 15.5f, 2.3f, iconPaint);
            c.drawCircle(cx + 9f, cy + 12f, 2.3f, iconPaint);
            return;
        }
        // Thunderstorm
        drawCloudShape(c, cx, cy - 6f, 1.05f, grey);
        iconPaint.setStyle(Paint.Style.FILL);
        iconPaint.setColor(orange);
        tmpPath.reset();
        tmpPath.moveTo(cx + 1f, cy + 4f);
        tmpPath.lineTo(cx - 6f, cy + 13.5f);
        tmpPath.lineTo(cx - 0.5f, cy + 13.5f);
        tmpPath.lineTo(cx - 3.5f, cy + 21f);
        tmpPath.lineTo(cx + 6.5f, cy + 10.5f);
        tmpPath.lineTo(cx + 1f, cy + 10.5f);
        tmpPath.close();
        c.drawPath(tmpPath, iconPaint);
    }

    private void drawMiddle(Canvas c) {
        // Top card: Storage Usage (used GB / total GB / available GB / percent bar)
        int disk = sys.optInt("disk", 0);
        double diskUsed = sys.optDouble("disk_used_gb", -1);
        double diskTotal = sys.optDouble("disk_total_gb", -1);
        double diskAvail = sys.optDouble("disk_avail_gb", -1);
        int diskCol = disk >= 90 ? red : disk >= 80 ? orange : green;

        card(c, 600, 18, 152, diskCol);
        txt(c, "存储占用", 616, 49, 18, white);
        String availStr = diskAvail >= 0 ? ("余 " + formatGB(diskAvail)) : "根分区 /";
        right(c, availStr, 852, 49, 15, grey, 130);

        String usedMain = diskUsed >= 0 ? formatGB(diskUsed) : (disk + "%");
        txt(c, usedMain, 614, 105, 42, white, 158);
        right(c, disk + "%", 852, 84, 21, diskCol, 76);
        if (diskTotal > 0) {
            right(c, "/ " + formatGB(diskTotal), 852, 108, 15, grey, 94);
        }
        for (int i = 0; i < 40; i++) {
            rect(c, 616 + i * 6, 132, 4, 18, (i * 2.5 < disk) ? diskCol : line);
        }

        // Bottom card: Optional AI Quota (or System/Network overview when quota disabled)
        boolean showQuota = quota != null && quota.optBoolean("enabled", false) && quota.optJSONObject("primary") != null;
        if (showQuota) {
            JSONObject q1 = quota.optJSONObject("primary");
            int rem = q1.optInt("remaining", -1);
            card(c, 600, 180, 152, orange);
            txt(c, q1.optString("label", "QUOTA"), 616, 212, 19, white, 110);
            right(c, q1.optString("window", "剩余额度"), 852, 212, 16, grey, 140);
            txt(c, val(rem, "%"), 614, 267, 49, white);
            long resetAt = q1.optLong("resets_at", 0);
            if (resetAt > 0) {
                long mins = Math.max(0, (resetAt - System.currentTimeMillis()) / 60000);
                right(c, fmt("%tH:%<tM 重置", new Date(resetAt)), 852, 246, 16, white, 120);
                right(c, fmt("还需 %d时%02d分", mins / 60, mins % 60), 852, 272, 15, grey, 120);
            }
            for (int i = 0; i < 40; i++) {
                rect(c, 616 + i * 6, 294, 4, 18, (rem >= 0 && i * 2.5 < rem) ? orange : line);
            }
        } else {
            card(c, 600, 180, 152, green);
            txt(c, "网络与系统", 616, 212, 18, white);
            right(c, sys.optString("net_iface", "LINUX"), 852, 212, 15, grey, 110);
            int mins = sys.optInt("up", 0) / 60;
            txt(c, fmt("%02d:%02d", mins / 60, mins % 60), 614, 267, 46, white);
            if (!sys.isNull("ping_ms")) {
                right(c, "延迟 " + sys.optInt("ping_ms") + " ms", 852, 250, 16, green, 120);
            }
            right(c, "持续运行", 852, 274, 15, grey, 110);
            rect(c, 616, 294, 236, 1, line);
            if (!sys.isNull("gpu_mem_total_gb")) {
                txt(c, fmt("显存 %.1f / %.1f GB", sys.optDouble("gpu_mem_used_gb", 0), sys.optDouble("gpu_mem_total_gb", 0)),
                        616, 316, 15, grey, 236);
            }
        }
    }

    private void drawProcesses(Canvas c) {
        card(c, 880, 18, 314, green);
        txt(c, "CPU 占用排行", 897, 50, 18, white);
        right(c, (int) Math.round(sys.optDouble("cpu", 0)) + "%", 1134, 50, 18, green, 60);
        rect(c, 897, 62, 236, 1, line);
        if (top == null || top.length() == 0) {
            txt(c, "等待进程数据", 898, 111, 17, grey);
            return;
        }
        int count = Math.min(top.length(), 9);
        for (int i = 0; i < count; i++) {
            JSONObject row = top.optJSONObject(i);
            if (row == null) continue;
            int y = 89 + 28 * i;
            txt(c, "0" + (i + 1), 896, y, 14, i < 3 ? green : grey);
            String name = row.optString("name", "");
            applyFont(17, name);
            int end = p.breakText(name, true, light == 1 ? 130 : 145, null);
            txt(c, end < name.length() ? name.substring(0, end) + "…" : name, 925, y, 17, white, 148);
            right(c, fmt("%.1f%%", row.optDouble("cpu", 0)), 1134, y, 16, grey, 60);
        }
    }

    private void drawStats(Canvas c) {
        String[] titles = {"CPU", "GPU", "内存", "网络 ↓"};
        int cpuTemp = sys.isNull("cpu_temp") ? -1 : (int) Math.round(sys.optDouble("cpu_temp"));
        int gpuTemp = sys.isNull("gpu_temp") ? -1 : (int) Math.round(sys.optDouble("gpu_temp"));
        int gpuPow = sys.isNull("gpu_power") ? -1 : (int) Math.round(sys.optDouble("gpu_power"));
        int gpuUtil = sys.isNull("gpu_util") ? -1 : (int) Math.round(sys.optDouble("gpu_util"));
        int pingMs = sys.isNull("ping_ms") ? -1 : sys.optInt("ping_ms");

        int cpuActive = sys.optInt("cpu_active_cores", -1);
        int cpuTotal = sys.optInt("cpu_total_cores", 0);
        int gpuActive = sys.isNull("gpu_active_cores") ? -1 : sys.optInt("gpu_active_cores", -1);
        int gpuTotal = sys.isNull("gpu_total_cores") ? 0 : sys.optInt("gpu_total_cores", 0);

        String cpuCoreTag = cpuTotal > 0 ? (cpuActive + "/" + cpuTotal + " 核") : "";
        String gpuCoreTag = "";
        if (gpuTotal > 0 && gpuActive >= 0) {
            gpuCoreTag = gpuActive + "/" + gpuTotal + " 核";
        } else if (!sys.isNull("gpu_mem_total_gb")) {
            gpuCoreTag = fmt("%.1f/%.0fG", sys.optDouble("gpu_mem_used_gb", 0), sys.optDouble("gpu_mem_total_gb", 0));
        }

        String[] topRight = {
                cpuCoreTag,
                gpuCoreTag,
                "",
                "↑ " + rate(sys.optDouble("net_up_bps", -1)) + "  " + val(pingMs, " ms")
        };

        String[] sub = {
                val(cpuTemp, "°C"),
                val(gpuTemp, "°C") + "  " + val(gpuPow, " W"),
                fmt("%.1f / %d GB", sys.optDouble("ram_used_gb", 0), Math.round(sys.optDouble("ram_total_gb", 0))),
                ""
        };

        for (int i = 0; i < 4; i++) {
            int x = 40 + i * 280;
            boolean hotAlert = (i == 0 && cpuTemp >= 90) || (i == 1 && gpuTemp >= 85);
            int col = hotAlert ? red : (i < 2 ? orange : green);
            card(c, x, 343, 151, pulseAlertColor(col, hotAlert));
            txt(c, titles[i], x + 15, 374, 18, col);
            if (!topRight[i].isEmpty()) {
                right(c, topRight[i], x + 254, 375, i == 3 ? 14 : 15, grey, 165);
            }
            String mainVal;
            if (i == 3) {
                mainVal = rate(sys.optDouble("net_down_bps", -1));
            } else if (i == 1 && gpuUtil < 0) {
                mainVal = "—";
            } else {
                mainVal = hist[i][59] + "%";
            }
            txt(c, mainVal, x + 14, 420, i == 3 ? 34 : 43, white);
            if (!sub[i].isEmpty()) {
                right(c, sub[i], x + 254, 416, 16, (i == 0 && cpuTemp >= 90) ? red : grey, 140);
            }
            for (int j = 0; j < 3; j++) rect(c, x + 15, 438 + j * 19, 240, 1, line);
            int max = i == 3 ? 1024 : 100;
            for (int z : hist[i]) max = Math.max(max, z);
            for (int k = 0; k < 60; k++) {
                int v = hist[i][k];
                float h = Math.max(1f, 41f * v / max);
                int barCol = col;
                if (i < 3) {
                    if (v >= 90) barCol = red;
                    else if (v >= 70) barCol = orange;
                }
                rect(c, x + 15 + k * 4, 479 - h, 2.8f, h, barCol);
            }
        }
    }

    private void drawPillBg(Canvas c, int x, int w, int fillCol, int strokeCol) {
        tmpRect.set(x, BAR_Y, x + w, BAR_Y + BAR_H);
        iconPaint.setStyle(Paint.Style.FILL);
        iconPaint.setColor(fillCol);
        c.drawRoundRect(tmpRect, 6f, 6f, iconPaint);
        if (strokeCol != 0) {
            iconPaint.setStyle(Paint.Style.STROKE);
            iconPaint.setStrokeWidth(1.5f);
            iconPaint.setColor(strokeCol);
            c.drawRoundRect(tmpRect, 6f, 6f, iconPaint);
        }
    }

    private void drawSettingsIconButton(Canvas c, int x, int w) {
        drawPillBg(c, x, w, line, 0);
        float cx = x + w / 2f;
        float cy = BAR_Y + BAR_H / 2f;
        int col = connected ? green : orange;
        iconPaint.setStyle(Paint.Style.STROKE);
        iconPaint.setStrokeWidth(2.2f);
        iconPaint.setStrokeCap(Paint.Cap.ROUND);
        iconPaint.setColor(col);
        // Clean link/network arcs icon
        tmpRect.set(cx - 10f, cy - 5f, cx + 10f, cy + 15f);
        c.drawArc(tmpRect, 225f, 90f, false, iconPaint);
        tmpRect.set(cx - 6f, cy - 1f, cx + 6f, cy + 11f);
        c.drawArc(tmpRect, 225f, 90f, false, iconPaint);
        iconPaint.setStyle(Paint.Style.FILL);
        c.drawCircle(cx, cy + 6.5f, 2.2f, iconPaint);
    }

    private void drawFontIconButton(Canvas c, int x, int w) {
        boolean custom = fontMode != 0;
        drawPillBg(c, x, w, line, custom ? orange : 0);
        txt(c, "Aa", x + 10, BAR_Y + 25, 16, custom ? orange : white, 26);
        right(c, FONT_SHORT[fontMode], x + w - 10, BAR_Y + 25, 15, custom ? orange : grey, 42);
    }

    private void drawLightIconButton(Canvas c, int x, int w) {
        boolean tinted = light != 0;
        drawPillBg(c, x, w, line, tinted ? orange : 0);
        float cx = x + w / 2f;
        float cy = BAR_Y + BAR_H / 2f;
        int col = tinted ? orange : white;
        iconPaint.setStrokeCap(Paint.Cap.ROUND);

        if (light == 0) {
            // Standard: crisp sun icon
            iconPaint.setStyle(Paint.Style.STROKE);
            iconPaint.setStrokeWidth(2f);
            iconPaint.setColor(col);
            c.drawCircle(cx, cy, 4.8f, iconPaint);
            for (int i = 0; i < 8; i++) {
                double a = i * Math.PI / 4.0;
                float r1 = 7.4f, r2 = 10.2f;
                c.drawLine(cx + (float) Math.cos(a) * r1, cy + (float) Math.sin(a) * r1,
                        cx + (float) Math.cos(a) * r2, cy + (float) Math.sin(a) * r2, iconPaint);
            }
        } else if (light == 1) {
            // Eye-care: crisp eye icon
            iconPaint.setStyle(Paint.Style.STROKE);
            iconPaint.setStrokeWidth(2.1f);
            iconPaint.setColor(col);
            tmpPath.reset();
            tmpPath.moveTo(cx - 11f, cy);
            tmpPath.quadTo(cx, cy - 10.5f, cx + 11f, cy);
            tmpPath.quadTo(cx, cy + 10.5f, cx - 11f, cy);
            tmpPath.close();
            c.drawPath(tmpPath, iconPaint);
            iconPaint.setStyle(Paint.Style.FILL);
            c.drawCircle(cx, cy, 3.2f, iconPaint);
        } else {
            // Night: crisp crescent moon icon
            iconPaint.setStyle(Paint.Style.FILL);
            iconPaint.setColor(col);
            c.drawCircle(cx - 1f, cy, 8.2f, iconPaint);
            iconPaint.setColor(line);
            c.drawCircle(cx + 3.2f, cy - 2.6f, 6.8f, iconPaint);
        }
    }

    private void drawMicIconButton(Canvas c, int x, int w, boolean on) {
        drawPillBg(c, x, w, on ? green : line, 0);
        float cx = x + w / 2f;
        float cy = BAR_Y + BAR_H / 2f;
        int col = on ? bg : grey;

        iconPaint.setStyle(Paint.Style.FILL);
        iconPaint.setColor(col);
        // Mic capsule
        tmpRect.set(cx - 3.6f, cy - 9.5f, cx + 3.6f, cy + 1.5f);
        c.drawRoundRect(tmpRect, 3.6f, 3.6f, iconPaint);

        // Mic cradle + stem
        iconPaint.setStyle(Paint.Style.STROKE);
        iconPaint.setStrokeWidth(2f);
        iconPaint.setStrokeCap(Paint.Cap.ROUND);
        tmpRect.set(cx - 6.8f, cy - 5.5f, cx + 6.8f, cy + 5.2f);
        c.drawArc(tmpRect, 0f, 180f, false, iconPaint);
        c.drawLine(cx, cy + 5.4f, cx, cy + 9.2f, iconPaint);
        c.drawLine(cx - 4.2f, cy + 9.2f, cx + 4.2f, cy + 9.2f, iconPaint);

        if (!on) {
            // Clean mute diagonal slash
            iconPaint.setStrokeWidth(2.2f);
            iconPaint.setColor(red);
            c.drawLine(cx - 9.5f, cy - 8.5f, cx + 9.5f, cy + 8.5f, iconPaint);
        }
    }

    private void drawSpeakerIconButton(Canvas c, int x, int w, boolean on) {
        drawPillBg(c, x, w, on ? green : line, 0);
        float cx = x + w / 2f;
        float cy = BAR_Y + BAR_H / 2f;
        int col = on ? bg : grey;

        // Speaker cone body
        iconPaint.setStyle(Paint.Style.FILL);
        iconPaint.setColor(col);
        tmpPath.reset();
        tmpPath.moveTo(cx - 10f, cy - 3.5f);
        tmpPath.lineTo(cx - 5.5f, cy - 3.5f);
        tmpPath.lineTo(cx - 0.5f, cy - 8.5f);
        tmpPath.lineTo(cx - 0.5f, cy + 8.5f);
        tmpPath.lineTo(cx - 5.5f, cy + 3.5f);
        tmpPath.lineTo(cx - 10f, cy + 3.5f);
        tmpPath.close();
        c.drawPath(tmpPath, iconPaint);

        iconPaint.setStyle(Paint.Style.STROKE);
        iconPaint.setStrokeWidth(2f);
        iconPaint.setStrokeCap(Paint.Cap.ROUND);
        if (on) {
            iconPaint.setColor(col);
            tmpRect.set(cx - 3.5f, cy - 5.5f, cx + 5.5f, cy + 5.5f);
            c.drawArc(tmpRect, -48f, 96f, false, iconPaint);
            tmpRect.set(cx - 5.5f, cy - 8.8f, cx + 9.5f, cy + 8.8f);
            c.drawArc(tmpRect, -48f, 96f, false, iconPaint);
        } else {
            iconPaint.setColor(red);
            c.drawLine(cx + 3f, cy - 4.2f, cx + 10f, cy + 4.2f, iconPaint);
            c.drawLine(cx + 10f, cy - 4.2f, cx + 3f, cy + 4.2f, iconPaint);
        }
    }

    private void drawPage2(Canvas c) {
        Date now = new Date();
        int bat = batteryPercent();
        for (int i = 0; i < 4; i++) rect(c, 48 + 7 * i, 25, 4, 18, orange);
        String host = sys.optString("host", "DESKPULSE").toUpperCase(Locale.ROOT);
        txt(c, host, 86, 41, 18, white, 175);
        txt(c, "深度监控", 270, 41, 17, orange, 100);
        String routeLabel = connected ? frame.optString("route", "USB") : "重连中";
        txt(c, routeLabel + (bat >= 0 ? (" · " + bat + "%") : ""), 380, 41, 16, connected ? green : orange, 130);

        String loadStr = fmt("负载 %.2f · %.2f · %.2f",
                sys.optDouble("load1", 0), sys.optDouble("load5", 0), sys.optDouble("load15", 0));
        String rightTop = loadStr + "   ·   " + fmt("%tH:%<tM:%<tS", now);
        if (autoShowingPage2 && autoRemainSec > 0) {
            rightTop = autoRemainSec + "s ↩   ·   " + rightTop;
        }
        right(c, rightTop, 1150, 41, 16, grey, 500);

        // --- Row 1: 3 wide cards (x=40, 417, 794; w=366, y=58, h=274) ---
        drawPerCoreCard(c, 40, 58, 366, 274);
        drawTopMemCard(c, 417, 58, 366, 274);
        drawGpuThermalCard(c, 794, 58, 366, 274);

        // --- Row 2: 3 compact cards (x=40, 417, 794; w=366, y=343, h=151) ---
        drawDiskIOCard(c, 40, 343, 366, 151);
        drawMemSwapCard(c, 417, 343, 366, 151);
        drawNetDetailCard(c, 794, 343, 366, 151);
    }

    private void drawPerCoreCard(Canvas c, int x, int y, int w, int h) {
        cardW(c, x, y, w, h, orange);
        txt(c, "CPU 逐核负载", x + 16, y + 31, 18, white, 160);
        int freq = sys.optInt("cpu_freq_mhz", 0);
        String freqTag = freq >= 1000 ? fmt("%.2f GHz", freq / 1000.0) : (freq > 0 ? (freq + " MHz") : "");
        if (!freqTag.isEmpty()) {
            right(c, freqTag, x + w - 16, y + 31, 16, orange, 110);
        }

        int threads = sys.optInt("threads", 0);
        int active = sys.optInt("cpu_active_cores", 0);
        int total = sys.optInt("cpu_total_cores", 0);
        txt(c, "活跃 " + active + "/" + total + " 核", x + 16, y + 55, 14, grey, 150);
        if (threads > 0) {
            right(c, "线程 " + threads, x + w - 16, y + 55, 14, grey, 120);
        }
        rect(c, x + 16, y + 66, w - 32, 1, line);

        JSONArray cores = sys.optJSONArray("cpu_per_core");
        if (cores == null || cores.length() == 0) {
            txt(c, "等待逐核数据", x + 16, y + 108, 16, grey);
            return;
        }
        int n = Math.min(cores.length(), 16);
        int cols = n <= 8 ? 1 : 2;
        int rows = (n + cols - 1) / cols;
        float colW = (w - 32f - (cols - 1) * 14f) / cols;
        float rowH = Math.min(31f, (h - 82f) / Math.max(1, rows));

        for (int i = 0; i < n; i++) {
            int colIdx = i / rows;
            int rowIdx = i % rows;
            float cx = x + 16 + colIdx * (colW + 14f);
            float cy = y + 84 + rowIdx * rowH;
            int pct = Math.max(0, Math.min(100, cores.optInt(i, 0)));
            int barCol = pct >= 85 ? red : pct >= 50 ? orange : pct >= 5 ? green : line;

            txt(c, fmt("C%02d", i), cx, cy + 5, 13, pct >= 5 ? white : grey, 32);
            float barX = cx + 36;
            float barW = colW - 76;
            rect(c, barX, cy - 5, barW, 10, line);
            if (pct > 0) {
                rect(c, barX, cy - 5, Math.max(2f, barW * pct / 100f), 10, barCol);
            }
            right(c, pct + "%", cx + colW, cy + 5, 13, pct >= 5 ? white : grey, 36);
        }
    }

    private void drawTopMemCard(Canvas c, int x, int y, int w, int h) {
        cardW(c, x, y, w, h, green);
        txt(c, "内存占用排行", x + 16, y + 31, 18, white, 160);
        double ramUsed = sys.optDouble("ram_used_gb", 0);
        double ramTot = sys.optDouble("ram_total_gb", 1);
        int ramPct = ramTot > 0 ? (int) Math.round(100.0 * ramUsed / ramTot) : 0;
        right(c, ramPct + "% · " + fmt("%.1fG", ramUsed), x + w - 16, y + 31, 16, green, 140);
        rect(c, x + 16, y + 44, w - 32, 1, line);

        JSONArray memTop = sys.optJSONArray("top_mem");
        if (memTop == null || memTop.length() == 0) {
            txt(c, "等待内存进程数据", x + 16, y + 92, 16, grey);
            return;
        }
        int count = Math.min(memTop.length(), 8);
        for (int i = 0; i < count; i++) {
            JSONObject row = memTop.optJSONObject(i);
            if (row == null) continue;
            int ry = y + 71 + 27 * i;
            txt(c, "0" + (i + 1), x + 16, ry, 14, i < 3 ? green : grey, 24);
            String name = row.optString("name", "");
            applyFont(16, name);
            int end = p.breakText(name, true, 210f, null);
            txt(c, end < name.length() ? name.substring(0, end) + "…" : name, x + 46, ry, 16, white, 215);
            right(c, formatMB(row.optDouble("mem_mb", 0)), x + w - 16, ry, 15, grey, 86);
        }
    }

    private void drawGpuThermalCard(Canvas c, int x, int y, int w, int h) {
        cardW(c, x, y, w, h, orange);
        String gName = sys.optString("gpu_name", "GPU 详情");
        txt(c, gName, x + 16, y + 31, 17, white, 250);
        String pstate = sys.optString("gpu_pstate", "");
        if (!pstate.isEmpty()) {
            right(c, pstate, x + w - 16, y + 31, 15, orange, 60);
        }

        // VRAM bar
        double vUsed = sys.optDouble("gpu_mem_used_gb", -1);
        double vTot = sys.optDouble("gpu_mem_total_gb", -1);
        if (vTot > 0 && vUsed >= 0) {
            int vPct = (int) Math.round(100.0 * vUsed / vTot);
            txt(c, fmt("显存  %.1f / %.1f GB", vUsed, vTot), x + 16, y + 58, 15, grey, 230);
            right(c, vPct + "%", x + w - 16, y + 58, 15, vPct >= 85 ? red : orange, 60);
            rect(c, x + 16, y + 68, w - 32, 9, line);
            rect(c, x + 16, y + 68, Math.max(2f, (w - 32f) * Math.min(100, vPct) / 100f), 9, orange);
        } else {
            txt(c, "显存信息暂不可用", x + 16, y + 62, 15, grey);
        }

        // GPU clocks & fan
        StringBuilder gInfo = new StringBuilder();
        if (!sys.isNull("gpu_clock_mhz")) {
            gInfo.append("核心 ").append(sys.optInt("gpu_clock_mhz")).append(" MHz");
        }
        if (!sys.isNull("gpu_mem_clock_mhz")) {
            if (gInfo.length() > 0) gInfo.append("  ·  ");
            gInfo.append("显存 ").append(sys.optInt("gpu_mem_clock_mhz")).append(" MHz");
        }
        if (gInfo.length() > 0) {
            txt(c, gInfo.toString(), x + 16, y + 101, 14, white, w - 32);
        }
        StringBuilder gSub = new StringBuilder();
        if (!sys.isNull("gpu_fan_pct")) {
            gSub.append("风扇 ").append(sys.optInt("gpu_fan_pct")).append("%");
        }
        if (!sys.isNull("gpu_power")) {
            if (gSub.length() > 0) gSub.append("  ·  ");
            gSub.append("功耗 ").append(Math.round(sys.optDouble("gpu_power"))).append(" W");
        }
        if (gSub.length() > 0) {
            txt(c, gSub.toString(), x + 16, y + 123, 14, grey, w - 32);
        }

        rect(c, x + 16, y + 138, w - 32, 1, line);
        txt(c, "温度传感器", x + 16, y + 162, 15, white, 150);

        // Combine CPU + GPU + hardware sensors into a clean 2-column grid (up to 6 items)
        java.util.List<String> labels = new java.util.ArrayList<>();
        java.util.List<Integer> temps = new java.util.ArrayList<>();
        if (!sys.isNull("cpu_temp")) {
            labels.add("CPU");
            temps.add((int) Math.round(sys.optDouble("cpu_temp")));
        }
        if (!sys.isNull("gpu_temp")) {
            labels.add("GPU");
            temps.add((int) Math.round(sys.optDouble("gpu_temp")));
        }
        JSONArray sensors = sys.optJSONArray("sensors");
        if (sensors != null) {
            for (int i = 0; i < sensors.length() && labels.size() < 6; i++) {
                JSONObject s = sensors.optJSONObject(i);
                if (s != null) {
                    labels.add(s.optString("label", "传感器"));
                    temps.add((int) Math.round(s.optDouble("temp", 0)));
                }
            }
        }
        float colW = (w - 32f - 16f) / 2f;
        for (int i = 0; i < labels.size(); i++) {
            int colIdx = i % 2;
            int rowIdx = i / 2;
            float sx = x + 16 + colIdx * (colW + 16f);
            float sy = y + 191 + rowIdx * 30f;
            int t = temps.get(i);
            int tCol = t >= 85 ? red : t >= 65 ? orange : green;
            txt(c, labels.get(i), sx, sy, 15, grey, colW - 56);
            right(c, t + "°C", sx + colW, sy, 16, tCol, 56);
        }
    }

    private void drawDiskIOCard(Canvas c, int x, int y, int w, int h) {
        cardW(c, x, y, w, h, orange);
        txt(c, "磁盘 I/O", x + 16, y + 31, 18, orange, 110);
        double rBps = sys.optDouble("disk_read_bps", 0);
        double wBps = sys.optDouble("disk_write_bps", 0);
        right(c, "读 " + rate(rBps) + "  写 " + rate(wBps), x + w - 16, y + 31, 14, grey, 225);

        txt(c, rate(rBps + wBps), x + 16, y + 76, 36, white, 220);
        right(c, "已用 " + sys.optInt("disk", 0) + "%", x + w - 16, y + 73, 15, grey, 110);

        for (int j = 0; j < 3; j++) rect(c, x + 16, y + 95 + j * 19, w - 32, 1, line);
        int max = 1024;
        for (int z : diskHist) max = Math.max(max, z);
        float step = (w - 32f) / 60f;
        for (int k = 0; k < 60; k++) {
            float bh = Math.max(1f, 41f * diskHist[k] / max);
            rect(c, x + 16 + k * step, y + 136 - bh, Math.max(2f, step - 1.5f), bh, orange);
        }
    }

    private void drawMemSwapCard(Canvas c, int x, int y, int w, int h) {
        cardW(c, x, y, w, h, green);
        txt(c, "内存 & Swap", x + 16, y + 31, 18, green, 150);
        double cached = sys.optDouble("ram_cached_gb", 0);
        right(c, fmt("缓存 %.1f GB", cached), x + w - 16, y + 31, 15, grey, 140);

        double ramUsed = sys.optDouble("ram_used_gb", 0);
        double ramTot = sys.optDouble("ram_total_gb", 0);
        double ramAvail = Math.max(0, ramTot - ramUsed);
        txt(c, fmt("已用 %.1f GB", ramUsed), x + 16, y + 68, 22, white, 165);
        right(c, fmt("可用 %.1f GB", ramAvail), x + w - 16, y + 68, 17, grey, 150);

        double swUsed = sys.optDouble("swap_used_gb", 0);
        double swTot = sys.optDouble("swap_total_gb", 0);
        int swPct = swTot > 0 ? (int) Math.round(100.0 * swUsed / swTot) : 0;
        String swStr = swTot > 0 ? fmt("Swap %.1f / %.1f GB", swUsed, swTot) : "未启用 Swap";
        txt(c, swStr, x + 16, y + 105, 15, grey, 240);
        right(c, swPct + "%", x + w - 16, y + 105, 15, swPct >= 60 ? orange : green, 60);

        int segs = 44;
        float swStep = (w - 32f) / segs;
        for (int i = 0; i < segs; i++) {
            rect(c, x + 16 + i * swStep, y + 118, Math.max(2f, swStep - 2f), 16,
                    (i * (100f / segs) < swPct) ? (swPct >= 60 ? orange : green) : line);
        }
    }

    private void drawNetDetailCard(Canvas c, int x, int y, int w, int h) {
        cardW(c, x, y, w, h, green);
        txt(c, "网络 & 连接", x + 16, y + 31, 18, green, 150);
        right(c, sys.optString("net_iface", "—"), x + w - 16, y + 31, 15, grey, 140);

        String ip = sys.optString("local_ip", "");
        txt(c, ip.isEmpty() ? "未分配 IP" : ip, x + 16, y + 73, 27, white, 225);
        int tcp = sys.optInt("tcp_conns", 0);
        right(c, "TCP " + tcp, x + w - 16, y + 71, 16, green, 95);

        rect(c, x + 16, y + 90, w - 32, 1, line);
        double rxTot = sys.optDouble("net_rx_total_gb", 0);
        double txTot = sys.optDouble("net_tx_total_gb", 0);
        txt(c, "累计 ↓ " + formatGB(rxTot) + "   ↑ " + formatGB(txTot), x + 16, y + 116, 15, white, w - 32);

        int pingMs = sys.isNull("ping_ms") ? -1 : sys.optInt("ping_ms");
        txt(c, "实时 ↓ " + rate(sys.optDouble("net_down_bps", 0)) + "   ↑ " + rate(sys.optDouble("net_up_bps", 0)),
                x + 16, y + 139, 14, grey, 240);
        if (pingMs >= 0) {
            right(c, pingMs + " ms", x + w - 16, y + 139, 14, pingMs > 120 ? orange : green, 80);
        }
    }

    private void drawDeckTile(Canvas c, int x, int y, int w, int h, String title, String sub, int accent, boolean active) {
        tmpRect.set(x, y, x + w, y + h);
        iconPaint.setStyle(Paint.Style.FILL);
        iconPaint.setColor(active ? accent : line);
        c.drawRoundRect(tmpRect, 8f, 8f, iconPaint);
        if (!active && accent != 0) {
            iconPaint.setStyle(Paint.Style.STROKE);
            iconPaint.setStrokeWidth(1.5f);
            iconPaint.setColor((accent & 0x00FFFFFF) | 0x88000000);
            c.drawRoundRect(tmpRect, 8f, 8f, iconPaint);
        }
        int titleCol = active ? bg : white;
        int subCol = active ? bg : grey;
        p.setTextAlign(Paint.Align.CENTER);
        txt(c, title, x + w / 2f, y + (sub.isEmpty() ? h * 0.58f : h * 0.48f), 20, titleCol, w - 20);
        if (!sub.isEmpty()) {
            txt(c, sub, x + w / 2f, y + h * 0.76f, 14, subCol, w - 20);
        }
        p.setTextAlign(Paint.Align.LEFT);
    }

    private void drawPage3(Canvas c) {
        Date now = new Date();
        int bat = batteryPercent();
        for (int i = 0; i < 4; i++) rect(c, 48 + 7 * i, 25, 4, 18, orange);
        String host = sys.optString("host", "DESKPULSE").toUpperCase(Locale.ROOT);
        txt(c, host, 86, 41, 18, white, 175);
        txt(c, "桌面中控", 270, 41, 17, green, 100);
        String routeLabel = connected ? frame.optString("route", "USB") : "重连中";
        txt(c, routeLabel + (bat >= 0 ? (" · " + bat + "%") : ""), 380, 41, 16, connected ? green : orange, 130);
        right(c, "MPRIS · CAM · DECK   ·   " + fmt("%tH:%<tM:%<tS", now), 1150, 41, 16, grey, 420);

        // --- Top-Left Card: Media Player & Master Volume (x=40, y=58, w=550, h=274) ---
        cardW(c, 40, 58, 550, 274, green);
        String player = media != null ? media.optString("player", "") : "";
        String mStatus = media != null ? media.optString("status", "") : "";
        String mTitle = media != null ? media.optString("title", "") : "";
        String mArtist = media != null ? media.optString("artist", "") : "";
        boolean playing = "Playing".equalsIgnoreCase(mStatus);

        txt(c, "媒体与音量控制", 58, 89, 18, white, 220);
        right(c, player.isEmpty() ? "未检测到播放器" : (player.toUpperCase(Locale.ROOT) + (playing ? " · 播放中" : " · 已暂停")),
                572, 89, 15, playing ? green : grey, 250);

        txt(c, mTitle.isEmpty() ? "当前无正在播放的媒体" : mTitle, 58, 126, 20, mTitle.isEmpty() ? grey : white, 514);
        if (!mArtist.isEmpty()) {
            txt(c, mArtist, 58, 152, 15, grey, 514);
        }

        // Media transport buttons: Prev / PlayPause / Next
        drawDeckTile(c, 58, 168, 158, 54, "⏮ 上一曲", "", 0, false);
        drawDeckTile(c, 230, 168, 170, 54, playing ? "⏸ 暂停" : "▶ 播放", "", green, playing);
        drawDeckTile(c, 414, 168, 158, 54, "下一曲 ⏭", "", 0, false);

        // Master Volume strip
        int vol = media != null ? media.optInt("vol", -1) : -1;
        boolean muted = media != null && media.optBoolean("muted", false);
        rect(c, 58, 238, 514, 1, line);
        txt(c, "主音量 " + (vol < 0 ? "—" : (muted ? "已静音" : (vol + "%"))), 58, 266, 16, muted ? red : white, 190);
        rect(c, 58, 278, 220, 10, line);
        if (vol > 0 && !muted) {
            rect(c, 58, 278, Math.min(220f, 220f * vol / 100f), 10, green);
        }
        drawDeckTile(c, 300, 252, 82, 58, "－", "音量", 0, false);
        drawDeckTile(c, 392, 252, 88, 58, muted ? "已静音" : "静音", "", muted ? red : orange, muted);
        drawDeckTile(c, 490, 252, 82, 58, "＋", "音量", 0, false);

        // --- Top-Right Card: Phone Camera / Virtual Webcam (x=604, y=58, w=546, h=274) ---
        cardW(c, 604, 58, 546, 274, camOn ? green : orange);
        int camFps = camStatus != null ? camStatus.optInt("fps", 0) : 0;
        String vdev = camStatus != null ? camStatus.optString("v4l2_device", "") : "";
        boolean v4l2On = camStatus != null && camStatus.optBoolean("v4l2_active", false);

        txt(c, "手机虚拟摄像头", 622, 89, 18, white, 220);
        right(c, camOn ? ("推流中 · " + camFps + " FPS") : "待机中", 1132, 89, 16, camOn ? green : grey, 180);

        String lensText = "back".equals(camFacing) ? "后置主摄" : "前置镜头";
        txt(c, "当前镜头：" + lensText + "  ·  720P MJPEG", 622, 126, 16, white, 500);
        String sinkText = v4l2On
                ? ("系统虚拟摄像头已激活：" + vdev)
                : (!vdev.isEmpty() ? ("检测到虚拟设备 " + vdev + "（开启后自动接入）") : "HTTP 预览流：127.0.0.1:15955/api/cam.mjpg");
        txt(c, sinkText, 622, 154, 14, v4l2On ? green : grey, 508);

        drawDeckTile(c, 622, 178, 252, 74, camOn ? "关闭摄像头" : "开启摄像头",
                camOn ? "点击停止推流" : "推流到电脑", green, camOn);
        drawDeckTile(c, 886, 178, 246, 74, "切换镜头",
                "当前：" + lensText, orange, false);

        txt(c, "音频外设：麦克风 " + (micOn ? "开" : "关") + "  ·  扬声器 " + (speakerOn ? "开" : "关") + "（可在右下角一键开关）",
                622, 296, 14, grey, 508);

        // --- Bottom Row: 4 Desktop Quick Action Tiles (x=40..1150, y=343, h=151) ---
        cardW(c, 40, 343, 1110, 151, orange);
        txt(c, "桌面快捷控制", 58, 374, 17, white, 220);
        right(c, "点击立即在电脑执行 · 支持在 config.json 自定义宏", 1132, 374, 14, grey, 420);

        String[] defaultLabels = {"截屏复制", "切换静音", "关闭显示器", "锁定电脑"};
        String[] defaultSubs = {"Spectacle / Grim", "Master Audio", "DPMS Off", "Lock Session"};
        for (int i = 0; i < 4; i++) {
            int tx = 58 + i * 272;
            String lbl = (macros != null && i < macros.length() && !macros.optString(i).isEmpty())
                    ? macros.optString(i) : defaultLabels[i];
            String sub = (macros != null && i < macros.length() && !macros.optString(i).isEmpty())
                    ? ("自定义宏 #" + (i + 1)) : defaultSubs[i];
            drawDeckTile(c, tx, 392, 258, 86, lbl, sub, i == 3 ? red : orange, false);
        }
    }

    private void drawCameraIconButton(Canvas c, int x, int w, boolean on) {
        drawPillBg(c, x, w, on ? green : line, pressedBtn == BTN_CAM_X ? orange : 0);
        float cx = x + w / 2f;
        float cy = BAR_Y + BAR_H / 2f;
        int col = on ? bg : grey;

        iconPaint.setStyle(Paint.Style.FILL);
        iconPaint.setColor(col);
        tmpRect.set(cx - 10f, cy - 6.5f, cx + 4.5f, cy + 6.5f);
        c.drawRoundRect(tmpRect, 2.5f, 2.5f, iconPaint);
        tmpPath.reset();
        tmpPath.moveTo(cx + 4.5f, cy - 2.5f);
        tmpPath.lineTo(cx + 10.5f, cy - 6f);
        tmpPath.lineTo(cx + 10.5f, cy + 6f);
        tmpPath.lineTo(cx + 4.5f, cy + 2.5f);
        tmpPath.close();
        c.drawPath(tmpPath, iconPaint);

        if (!on) {
            iconPaint.setStyle(Paint.Style.STROKE);
            iconPaint.setStrokeWidth(2.1f);
            iconPaint.setStrokeCap(Paint.Cap.ROUND);
            iconPaint.setColor(red);
            c.drawLine(cx - 9.5f, cy - 8.5f, cx + 9.5f, cy + 8.5f, iconPaint);
        }
    }

    private void drawNotifIconButton(Canvas c, int x, int w) {
        boolean hasUnread = unreadNotifCount > 0;
        boolean open = notifDrawerOpen;
        int fill = open ? orange : line;
        int border = (hasUnread || pressedBtn == BTN_NOTIF_X) ? orange : 0;
        drawPillBg(c, x, w, fill, border);
        float cx = x + w / 2f;
        float cy = BAR_Y + BAR_H / 2f;
        drawBellIcon(c, cx, cy, 0.95f, open ? bg : (hasUnread ? orange : white));
        if (hasUnread && !open) {
            iconPaint.setStyle(Paint.Style.FILL);
            iconPaint.setColor(red);
            c.drawCircle(x + w - 10f, BAR_Y + 9.5f, 7.2f, iconPaint);
            String badge = unreadNotifCount > 9 ? "9+" : String.valueOf(unreadNotifCount);
            p.setTextAlign(Paint.Align.CENTER);
            txt(c, badge, x + w - 10f, BAR_Y + 13.5f, 10.5f, 0xffffffff, 14f);
            p.setTextAlign(Paint.Align.LEFT);
        }
    }

    private void drawPageIndicator(Canvas c, int x, int w) {
        drawPillBg(c, x, w, line, pressedBtn == BTN_PAGE_X ? orange : 0);
        float cy = BAR_Y + BAR_H / 2f;
        iconPaint.setStyle(Paint.Style.FILL);
        for (int i = 0; i < PAGE_COUNT; i++) {
            float cx = x + w * (0.24f + i * 0.26f);
            boolean active = (currentPage == i);
            iconPaint.setColor(active ? orange : grey);
            c.drawCircle(cx, cy, active ? 4.8f : 3.1f, iconPaint);
        }
    }

    private void drawSkinIconButton(Canvas c, int x, int w) {
        boolean custom = skinMode != 0;
        drawPillBg(c, x, w, line, (custom || pressedBtn == BTN_SKIN_X) ? orange : 0);
        float cx = x + w / 2f;
        float cy = BAR_Y + BAR_H / 2f;
        int col = custom ? orange : white;
        iconPaint.setStyle(Paint.Style.STROKE);
        iconPaint.setStrokeWidth(1.8f);
        iconPaint.setColor(col);
        c.drawRect(cx - 7.5f, cy - 7.5f, cx - 1.5f, cy - 1.5f, iconPaint);
        c.drawRect(cx + 1.5f, cy - 7.5f, cx + 7.5f, cy - 1.5f, iconPaint);
        c.drawRect(cx - 7.5f, cy + 1.5f, cx - 1.5f, cy + 7.5f, iconPaint);
        iconPaint.setStyle(Paint.Style.FILL);
        c.drawRect(cx + 1.5f, cy + 1.5f, cx + 7.5f, cy + 7.5f, iconPaint);
    }

    private void drawBottomBar(Canvas c) {
        int mins = sys.optInt("up", 0) / 60;
        StringBuilder footer = new StringBuilder();
        footer.append(fmt("运行 %02d:%02d", mins / 60, mins % 60));
        if (!sys.isNull("gpu_mem_total_gb") && sys.optDouble("gpu_mem_total_gb", 0) > 0) {
            footer.append(fmt("   ·   显存 %.1f / %.1f GB",
                    sys.optDouble("gpu_mem_used_gb", 0), sys.optDouble("gpu_mem_total_gb", 0)));
        }
        String nic = sys.optString("net_iface", "");
        if (!nic.isEmpty()) {
            footer.append("   ·   ").append(nic);
        }
        txt(c, footer.toString(), 47, 523, 15, grey, 562);

        drawNotifIconButton(c, BTN_NOTIF_X, BTN_NOTIF_W);
        drawPageIndicator(c, BTN_PAGE_X, BTN_PAGE_W);
        drawSkinIconButton(c, BTN_SKIN_X, BTN_SKIN_W);
        drawSettingsIconButton(c, BTN_CONN_X, BTN_CONN_W);
        drawFontIconButton(c, BTN_FONT_X, BTN_FONT_W);
        drawLightIconButton(c, BTN_LIGHT_X, BTN_LIGHT_W);
        drawCameraIconButton(c, BTN_CAM_X, BTN_CAM_W, camOn);
        drawMicIconButton(c, BTN_MIC_X, BTN_MIC_W, micOn);
        drawSpeakerIconButton(c, BTN_SPK_X, BTN_SPK_W, speakerOn);
    }

    @Override
    public boolean onTouchEvent(MotionEvent e) {
        float vx = e.getX() * 1200f / Math.max(1, getWidth());
        float vy = e.getY() * 540f / Math.max(1, getHeight());

        if (e.getAction() == MotionEvent.ACTION_DOWN) {
            touchDownX = e.getX();
            touchDownY = e.getY();
            pressedBtn = (vy >= 492) ? hitBottomBtn(vx) : -1;
            if (pressedBtn >= 0) invalidate();
            return true;
        }
        if (e.getAction() == MotionEvent.ACTION_CANCEL) {
            pressedBtn = -1;
            invalidate();
            return true;
        }
        if (e.getAction() != MotionEvent.ACTION_UP) {
            return true;
        }
        pressedBtn = -1;

        // Horizontal swipe switches between Page 1 / Page 2 / Page 3
        float dx = e.getX() - touchDownX;
        float dy = e.getY() - touchDownY;

        // Handle active heads-up notification banner tap or swipe-up dismiss
        if (activeNotif != null && SystemClock.elapsedRealtime() < notifUntilMs
                && vx >= 180 && vx <= 1020 && vy >= 8 && vy <= 126) {
            activeNotif = null;
            if (dy < -25f || vx >= 935f) {
                invalidate();
                return true;
            }
            notifDrawerOpen = true;
            unreadNotifCount = 0;
            invalidate();
            return true;
        }

        // Handle open Notification History Drawer interactions
        if (notifDrawerOpen) {
            if (vy >= 492) {
                if (vx >= BTN_NOTIF_X && vx <= BTN_NOTIF_X + BTN_NOTIF_W) {
                    notifDrawerOpen = false;
                    invalidate();
                    return true;
                }
                notifDrawerOpen = false;
                dispatchBottomTap(vx);
                return true;
            }
            int dxBox = 140, dyBox = 26, dwBox = 920, dhBox = 454;
            // Clear button
            if (vx >= dxBox + dwBox - 196 && vx <= dxBox + dwBox - 112 && vy >= dyBox + 16 && vy <= dyBox + 52) {
                actions.onDesktopAction("clear_notifications");
                notifications = null;
                unreadNotifCount = 0;
                activeNotif = null;
                showHint("已清空通知记录");
                invalidate();
                return true;
            }
            // Close button or tap outside box
            if ((vx >= dxBox + dwBox - 102 && vx <= dxBox + dwBox - 18 && vy >= dyBox + 16 && vy <= dyBox + 52)
                    || vx < dxBox || vx > dxBox + dwBox || vy < dyBox || vy > dyBox + dhBox) {
                notifDrawerOpen = false;
                invalidate();
                return true;
            }
            return true;
        }

        if (frame != null && sys != null
                && Math.abs(dx) > Math.max(60f, getWidth() * 0.08f)
                && Math.abs(dx) > Math.abs(dy) * 1.3f) {
            int next = dx < 0 ? (currentPage + 1) % PAGE_COUNT : (currentPage + PAGE_COUNT - 1) % PAGE_COUNT;
            setPage(next, true);
            return true;
        }

        if (frame == null || sys == null) {
            if (vy >= 270 && vy <= 334) {
                if (vx >= 630 && vx <= 855) { actions.onOpenSettings(); return true; }
                if (vx >= 872 && vx <= 1100) { actions.onReconnectNow(); return true; }
            }
            if (vy >= 492) {
                dispatchBottomTap(vx);
            }
            return true;
        }

        if (vy >= 492) {
            dispatchBottomTap(vx);
            return true;
        }

        // Page 3 interactive Desktop Deck & Camera buttons
        if (currentPage == 2) {
            if (vy >= 168 && vy <= 222) {
                if (vx >= 58 && vx <= 216) { actions.onDesktopAction("media_prev"); showHint("⏮ 上一曲"); return true; }
                if (vx >= 230 && vx <= 400) { actions.onDesktopAction("media_play_pause"); showHint("⏯ 播放 / 暂停"); return true; }
                if (vx >= 414 && vx <= 572) { actions.onDesktopAction("media_next"); showHint("⏭ 下一曲"); return true; }
            }
            if (vy >= 252 && vy <= 310) {
                if (vx >= 300 && vx <= 382) { actions.onDesktopAction("vol_down"); showHint("🔉 音量 -5%"); return true; }
                if (vx >= 392 && vx <= 480) { actions.onDesktopAction("vol_mute"); showHint("🔇 切换静音"); return true; }
                if (vx >= 490 && vx <= 572) { actions.onDesktopAction("vol_up"); showHint("🔊 音量 +5%"); return true; }
            }
            if (vy >= 178 && vy <= 252) {
                if (vx >= 622 && vx <= 874) { actions.onToggleCamera(); return true; }
                if (vx >= 886 && vx <= 1132) { actions.onSwitchCameraFacing(); return true; }
            }
            if (vy >= 392 && vy <= 478) {
                String[] defaultActs = {"screenshot", "vol_mute", "screen_off", "lock_screen"};
                String[] defaultHints = {"已触发截屏复制", "已切换静音", "已关闭显示器", "已锁定电脑"};
                for (int i = 0; i < 4; i++) {
                    int tx = 58 + i * 272;
                    if (vx >= tx && vx <= tx + 258) {
                        if (macros != null && i < macros.length() && !macros.optString(i).isEmpty()) {
                            actions.onDesktopAction("macro:" + i);
                            showHint("执行 · " + macros.optString(i));
                        } else {
                            actions.onDesktopAction(defaultActs[i]);
                            showHint(defaultHints[i]);
                        }
                        return true;
                    }
                }
            }
        }
        invalidate();
        return true;
    }

    private int hitBottomBtn(float x) {
        if (x >= BTN_NOTIF_X && x <= BTN_NOTIF_X + BTN_NOTIF_W) return BTN_NOTIF_X;
        if (x >= BTN_PAGE_X && x <= BTN_PAGE_X + BTN_PAGE_W) return BTN_PAGE_X;
        if (x >= BTN_SKIN_X && x <= BTN_SKIN_X + BTN_SKIN_W) return BTN_SKIN_X;
        if (x >= BTN_CONN_X && x <= BTN_CONN_X + BTN_CONN_W) return BTN_CONN_X;
        if (x >= BTN_FONT_X && x <= BTN_FONT_X + BTN_FONT_W) return BTN_FONT_X;
        if (x >= BTN_LIGHT_X && x <= BTN_LIGHT_X + BTN_LIGHT_W) return BTN_LIGHT_X;
        if (x >= BTN_CAM_X && x <= BTN_CAM_X + BTN_CAM_W) return BTN_CAM_X;
        if (x >= BTN_MIC_X && x <= BTN_MIC_X + BTN_MIC_W) return BTN_MIC_X;
        if (x >= BTN_SPK_X && x <= BTN_SPK_X + BTN_SPK_W) return BTN_SPK_X;
        return -1;
    }

    private void dispatchBottomTap(float x) {
        if (frame != null && x >= BTN_NOTIF_X && x <= BTN_NOTIF_X + BTN_NOTIF_W) {
            notifDrawerOpen = !notifDrawerOpen;
            if (notifDrawerOpen) {
                unreadNotifCount = 0;
                activeNotif = null;
            }
        } else if (frame != null && x >= BTN_PAGE_X && x <= BTN_PAGE_X + BTN_PAGE_W) setPage((currentPage + 1) % PAGE_COUNT, true);
        else if (x >= BTN_SKIN_X && x <= BTN_SKIN_X + BTN_SKIN_W) actions.onCycleSkin();
        else if (x >= BTN_CONN_X && x <= BTN_CONN_X + BTN_CONN_W) actions.onOpenSettings();
        else if (x >= BTN_FONT_X && x <= BTN_FONT_X + BTN_FONT_W) actions.onCycleFont();
        else if (x >= BTN_LIGHT_X && x <= BTN_LIGHT_X + BTN_LIGHT_W) actions.onCycleLight();
        else if (frame != null && x >= BTN_CAM_X && x <= BTN_CAM_X + BTN_CAM_W) actions.onToggleCamera();
        else if (frame != null && x >= BTN_MIC_X && x <= BTN_MIC_X + BTN_MIC_W) actions.onToggleMic();
        else if (frame != null && x >= BTN_SPK_X && x <= BTN_SPK_X + BTN_SPK_W) actions.onToggleSpeaker();
        invalidate();
    }
}
