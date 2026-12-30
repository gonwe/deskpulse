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
        void onToggleMic();
        void onToggleSpeaker();
        void onOpenSettings();
        void onReconnectNow();
    }

    private static final String[] LIGHT_NAMES = {"标准", "护眼", "夜间"};
    private static final String[] FONT_NAMES = {"默认", "EVA", "工控"};
    private static final String[] FONT_SHORT = {"默", "EVA", "工"};

    // Compact bottom-bar icon pill geometry (right-aligned inside x=40..1150)
    private static final int BAR_Y = 499;
    private static final int BAR_H = 38;
    private static final int BTN_PAGE_X = 676, BTN_PAGE_W = 54;
    private static final int BTN_SKIN_X = 740, BTN_SKIN_W = 54;
    private static final int BTN_CONN_X = 804, BTN_CONN_W = 52;
    private static final int BTN_FONT_X = 866, BTN_FONT_W = 86;
    private static final int BTN_LIGHT_X = 962, BTN_LIGHT_W = 56;
    private static final int BTN_MIC_X = 1028, BTN_MIC_W = 56;
    private static final int BTN_SPK_X = 1094, BTN_SPK_W = 56;
    private static final int PAGE_COUNT = 2;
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
    private float touchDownX = 0f;
    private float touchDownY = 0f;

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
    private boolean connected = false;
    private String statusMessage = "正在连接电脑...";

    private JSONObject frame;
    private JSONObject sys;
    private JSONObject wx;
    private JSONObject quota;
    private JSONArray top;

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
        fontMode = index;
        invalidate();
    }

    public void setSkinMode(int index) {
        if (index < 0 || index > 3) index = 0;
        skinMode = index;
        applyPalette();
        invalidate();
    }

    public void setPage(int page, boolean notify) {
        int next = (page >= 0 && page < PAGE_COUNT) ? page : 0;
        if (next != currentPage) {
            currentPage = next;
            autoShowingPage2 = false;
            pageStateSinceMs = SystemClock.elapsedRealtime();
            if (notify) actions.onPageChanged(currentPage);
            invalidate();
        }
    }

    public void setLight(int index) {
        if (index < 0 || index >= PALETTES.length) index = 1;
        light = index;
        applyPalette();
        invalidate();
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
        this.top = sys != null ? sys.optJSONArray("top") : null;
        this.connected = true;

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
                p.setTextScaleX(0.96f);
                p.setLetterSpacing(0.03f);
                p.setTextSize(size + 2f);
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
                currentPage = 1;
                autoShowingPage2 = true;
                pageStateSinceMs = now;
                autoRemainSec = rotateStaySec;
                actions.onPageChanged(currentPage);
            }
        } else if (autoShowingPage2) {
            long remainMs = rotateStaySec * 1000L - elapsed;
            if (remainMs <= 0) {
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

        if (currentPage == 0) {
            drawClock(c);
            drawMiddle(c);
            drawProcesses(c);
            drawStats(c);
        } else {
            drawPage2(c);
        }
        drawBottomBar(c);
        c.restore();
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

        // Horizontal divider above Air Quality strip
        rect(c, 48, 244, 529, 1, line);

        // Dedicated Air Quality strip (x=48..577, y=258..330)
        int aqi = wx != null ? wx.optInt("aqi", -1) : -1;
        int aqiCol = aqi < 0 ? grey : aqi > 80 ? red : aqi > 40 ? orange : green;
        String aqiDesc = aqi < 0 ? "等待更新" : aqi <= 20 ? "优" : aqi <= 40 ? "良" : aqi <= 60 ? "中等" : aqi <= 80 ? "较差" : aqi <= 100 ? "很差" : "极差";

        rect(c, 48, 264, 4, 56, aqiCol);
        txt(c, "空气质量", 62, 284, 16, white, 86);
        txt(c, "EU AQI", 62, 314, 14, grey, 86);

        txt(c, val(aqi, ""), 158, 314, 44, aqiCol, 68);
        txt(c, aqiDesc, 228, 310, 20, aqiCol, 86);

        int pm25 = wx != null ? wx.optInt("pm25", -1) : -1;
        int pm10 = wx != null ? wx.optInt("pm10", -1) : -1;
        int o3 = wx != null ? wx.optInt("o3", -1) : -1;

        right(c, "PM2.5", 398, 282, 14, grey, 72);
        right(c, val(pm25, ""), 398, 314, 22, white, 72);

        right(c, "PM10", 490, 282, 14, grey, 72);
        right(c, val(pm10, ""), 490, 314, 22, white, 72);

        right(c, "O₃", 577, 282, 14, grey, 72);
        right(c, val(o3, ""), 577, 314, 22, white, 72);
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
            int col = i < 2 ? orange : green;
            card(c, x, 343, 151, col);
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
                float h = Math.max(1f, 41f * hist[i][k] / max);
                rect(c, x + 15 + k * 4, 479 - h, 2.8f, h, col);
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

    private void drawPageIndicator(Canvas c, int x, int w) {
        drawPillBg(c, x, w, line, 0);
        float cy = BAR_Y + BAR_H / 2f;
        float cx1 = x + w * 0.34f;
        float cx2 = x + w * 0.66f;
        iconPaint.setStyle(Paint.Style.FILL);
        iconPaint.setColor(currentPage == 0 ? orange : grey);
        c.drawCircle(cx1, cy, currentPage == 0 ? 5.2f : 3.5f, iconPaint);
        iconPaint.setColor(currentPage == 1 ? orange : grey);
        c.drawCircle(cx2, cy, currentPage == 1 ? 5.2f : 3.5f, iconPaint);
    }

    private void drawSkinIconButton(Canvas c, int x, int w) {
        boolean custom = skinMode != 0;
        drawPillBg(c, x, w, line, custom ? orange : 0);
        float cx = x + w / 2f;
        float cy = BAR_Y + BAR_H / 2f;
        int col = custom ? orange : white;
        iconPaint.setStyle(Paint.Style.STROKE);
        iconPaint.setStrokeWidth(1.8f);
        iconPaint.setColor(col);
        // 2x2 grid / panel skin icon
        c.drawRect(cx - 8f, cy - 8f, cx - 1.5f, cy - 1.5f, iconPaint);
        c.drawRect(cx + 1.5f, cy - 8f, cx + 8f, cy - 1.5f, iconPaint);
        c.drawRect(cx - 8f, cy + 1.5f, cx - 1.5f, cy + 8f, iconPaint);
        iconPaint.setStyle(Paint.Style.FILL);
        c.drawRect(cx + 1.5f, cy + 1.5f, cx + 8f, cy + 8f, iconPaint);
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
        txt(c, footer.toString(), 47, 523, 15, grey, 610);

        drawPageIndicator(c, BTN_PAGE_X, BTN_PAGE_W);
        drawSkinIconButton(c, BTN_SKIN_X, BTN_SKIN_W);
        drawSettingsIconButton(c, BTN_CONN_X, BTN_CONN_W);
        drawFontIconButton(c, BTN_FONT_X, BTN_FONT_W);
        drawLightIconButton(c, BTN_LIGHT_X, BTN_LIGHT_W);
        drawMicIconButton(c, BTN_MIC_X, BTN_MIC_W, micOn);
        drawSpeakerIconButton(c, BTN_SPK_X, BTN_SPK_W, speakerOn);
    }

    @Override
    public boolean onTouchEvent(MotionEvent e) {
        if (e.getAction() == MotionEvent.ACTION_DOWN) {
            touchDownX = e.getX();
            touchDownY = e.getY();
            return true;
        }
        if (e.getAction() != MotionEvent.ACTION_UP) {
            return true;
        }

        // Horizontal swipe switches between Page 1 (Overview) and Page 2 (Deep Dive)
        float dx = e.getX() - touchDownX;
        float dy = e.getY() - touchDownY;
        if (frame != null && sys != null
                && Math.abs(dx) > Math.max(60f, getWidth() * 0.08f)
                && Math.abs(dx) > Math.abs(dy) * 1.3f) {
            int next = dx < 0 ? (currentPage + 1) % PAGE_COUNT : (currentPage + PAGE_COUNT - 1) % PAGE_COUNT;
            setPage(next, true);
            return true;
        }

        float x = e.getX() * 1200f / Math.max(1, getWidth());
        float y = e.getY() * 540f / Math.max(1, getHeight());

        if (frame == null || sys == null) {
            if (y >= 270 && y <= 334) {
                if (x >= 630 && x <= 855) {
                    actions.onOpenSettings();
                    return true;
                }
                if (x >= 872 && x <= 1100) {
                    actions.onReconnectNow();
                    return true;
                }
            }
            if (y >= 492) {
                if (x >= BTN_SKIN_X && x <= BTN_SKIN_X + BTN_SKIN_W) actions.onCycleSkin();
                else if (x >= BTN_CONN_X && x <= BTN_CONN_X + BTN_CONN_W) actions.onOpenSettings();
                else if (x >= BTN_FONT_X && x <= BTN_FONT_X + BTN_FONT_W) actions.onCycleFont();
                else if (x >= BTN_LIGHT_X && x <= BTN_LIGHT_X + BTN_LIGHT_W) actions.onCycleLight();
            }
            return true;
        }

        if (y >= 492) {
            if (x >= BTN_PAGE_X && x <= BTN_PAGE_X + BTN_PAGE_W) setPage((currentPage + 1) % PAGE_COUNT, true);
            else if (x >= BTN_SKIN_X && x <= BTN_SKIN_X + BTN_SKIN_W) actions.onCycleSkin();
            else if (x >= BTN_CONN_X && x <= BTN_CONN_X + BTN_CONN_W) actions.onOpenSettings();
            else if (x >= BTN_FONT_X && x <= BTN_FONT_X + BTN_FONT_W) actions.onCycleFont();
            else if (x >= BTN_LIGHT_X && x <= BTN_LIGHT_X + BTN_LIGHT_W) actions.onCycleLight();
            else if (x >= BTN_MIC_X && x <= BTN_MIC_X + BTN_MIC_W) actions.onToggleMic();
            else if (x >= BTN_SPK_X && x <= BTN_SPK_X + BTN_SPK_W) actions.onToggleSpeaker();
        }
        return true;
    }
}
