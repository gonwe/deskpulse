package io.github.deskpulse.app;

import android.content.Context;
import android.content.SharedPreferences;

public final class ConnectionConfig {
    private static final String PREF = "deskpulse_prefs";
    private static final String KEY_TOKEN = "token";
    private static final String KEY_LAN_HOST = "lan_host";
    private static final String KEY_PORT = "port";
    private static final String KEY_LIGHT = "light";
    private static final String KEY_FONT = "font";
    private static final String KEY_SKIN = "skin";

    public static final int DEFAULT_PORT = 15954;

    private final SharedPreferences prefs;

    public ConnectionConfig(Context ctx) {
        this.prefs = ctx.getSharedPreferences(PREF, Context.MODE_PRIVATE);
    }

    public String getToken() {
        return prefs.getString(KEY_TOKEN, "");
    }

    public String getLanHost() {
        return prefs.getString(KEY_LAN_HOST, "");
    }

    public int getPort() {
        int p = prefs.getInt(KEY_PORT, DEFAULT_PORT);
        return (p > 0 && p <= 65535) ? p : DEFAULT_PORT;
    }

    public int getLightMode() {
        int v = prefs.getInt(KEY_LIGHT, 1);
        return (v >= 0 && v <= 2) ? v : 1;
    }

    public int getFontMode() {
        int v = prefs.getInt(KEY_FONT, 0);
        return (v >= 0 && v <= 2) ? v : 0;
    }

    public int getSkinMode() {
        int v = prefs.getInt(KEY_SKIN, 0);
        return (v >= 0 && v <= 3) ? v : 0;
    }

    public void saveConnection(String lanHost, int port, String token) {
        prefs.edit()
                .putString(KEY_LAN_HOST, lanHost == null ? "" : lanHost.trim())
                .putInt(KEY_PORT, (port > 0 && port <= 65535) ? port : DEFAULT_PORT)
                .putString(KEY_TOKEN, token == null ? "" : token.trim())
                .apply();
    }

    public void saveAdbSession(String token, int port) {
        SharedPreferences.Editor ed = prefs.edit();
        if (token != null && !token.trim().isEmpty()) {
            ed.putString(KEY_TOKEN, token.trim());
        }
        if (port > 0 && port <= 65535) {
            ed.putInt(KEY_PORT, port);
        }
        ed.apply();
    }

    public void setLightMode(int mode) {
        if (mode >= 0 && mode <= 2) {
            prefs.edit().putInt(KEY_LIGHT, mode).apply();
        }
    }

    public void setFontMode(int mode) {
        if (mode >= 0 && mode <= 2) {
            prefs.edit().putInt(KEY_FONT, mode).apply();
        }
    }

    public void setSkinMode(int mode) {
        if (mode >= 0 && mode <= 3) {
            prefs.edit().putInt(KEY_SKIN, mode).apply();
        }
    }
}
