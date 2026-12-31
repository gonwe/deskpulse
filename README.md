<div align="center">

# DeskPulse

**把闲置 Android 手机压榨到极致：Linux 桌面实时监控副屏 · 双向虚拟音频 · 虚拟摄像头 · 桌面中控台 · KDE 通知镜像**

[![CI](https://github.com/gonwe/deskpulse/actions/workflows/ci.yml/badge.svg)](https://github.com/gonwe/deskpulse/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/gonwe/deskpulse?include_prereleases&label=Release&color=f6ad62)](https://github.com/gonwe/deskpulse/releases)
[![License: MIT](https://img.shields.io/badge/License-MIT-62dfbf.svg)](LICENSE)
[![Go](https://img.shields.io/badge/Go-1.22%2B-00ADD8?logo=go&logoColor=white)](daemon/go.mod)
[![Android](https://img.shields.io/badge/Android-9.0%2B%20(API%2028)-3DDC84?logo=android&logoColor=white)](android/)
[![KDE Plasma 6](https://img.shields.io/badge/KDE-Plasma%206-1D99F3?logo=kde&logoColor=white)](kde-plasmoid/)

简体中文 | [English](README.en.md)

<br>

<img src="docs/screenshots/page1-industrial.png" alt="DeskPulse Industrial HMI Overview" width="92%" />

</div>

---

## 为什么做 DeskPulse？

抽屉里那台吃灰的旧 Android 手机，其实同时拥有 **高刷屏幕 + 麦克风 + 扬声器 + 高清摄像头 + 触控面板**。  
**DeskPulse** 用一个**零 CGo、零 Electron、仅依赖 `godbus`** 的轻量 Go 守护进程，把旧手机彻底变成 Linux 桌面的全能硬件扩展坞，并深度适配 **KDE Plasma 6**：

| 能力模块 | 说明 |
| :--- | :--- |
| **三页触控仪表盘** | 总览（时钟/农历/天气/AQI/存储/AI 额度/Top 进程）· 深度监控（逐核 CPU/内存榜/6 路温度/磁盘 I/O/Swap/网络）· 桌面中控（MPRIS 切歌/主音量/摄像头/自定义宏） |
| **4 套皮肤 × 3 套完整中英字体** | 极简 / 工控 HMI / EVA NERV / 矩阵终端；内置 SIL OFL 开源字体（EVA 明朝、站酷庆科黄油体、Chakra Petch、Share Tech Mono、Anton） |
| **KDE 桌面通知实时提醒** | 纯 Go 监听 D-Bus `org.freedesktop.Notifications`，微信/邮件/系统通知毫秒级弹到手机顶部，支持轻提示音/震动、未读角标、通知记录抽屉与 KDE 勿扰联动 |
| **PipeWire 双向虚拟音频** | 48 kHz 虚拟麦克风（远场语音拾音通路 + `0.5×~6.0×` 防爆音软限幅增益）+ 虚拟扬声器，可直接用于 `hex` 语音输入、会议与日常播放 |
| **手机虚拟摄像头** | 720P MJPEG 前/后置镜头推流，自带 HTTP 预览流；配合 `v4l2loopback` 自动挂载为 `/dev/videoX`，Chrome / OBS / 微信 / Zoom 直接调用 |
| **原生托盘 + KDE 插件 + Web 预览** | 兼容 KDE Plasma 6 面板部件与全桌面 `StatusNotifierItem` 托盘，内嵌 Web 设置页与实时手机画面预览（`http://127.0.0.1:15955/`） |
| **三种无缝连接方式** | USB ADB 即插即连（自动注入 Token）、手机桌面图标独立启动秒连、局域网 Wi-Fi 直连（不依赖无线 ADB） |
| **护眼与防烧屏设计** | 标准/护眼/夜间三档调光、分时段自动夜间模式、定时自动切页轮播、OLED 微位移像素偏移 |

---

## 实机预览

<table>
  <tr>
    <td align="center" width="50%">
      <img src="docs/screenshots/page1-eva.png" alt="EVA NERV Skin" width="100%" /><br/>
      <sub><b>第 1 页 · 总览（EVA NERV 皮肤 + EVA 明朝字体）</b></sub>
    </td>
    <td align="center" width="50%">
      <img src="docs/screenshots/page2-deepdive.png" alt="Deep Dive Page 2" width="100%" /><br/>
      <sub><b>第 2 页 · 深度硬件监控（逐核 CPU / 内存榜 / 6 路传感器 / 磁盘与网络）</b></sub>
    </td>
  </tr>
  <tr>
    <td align="center" width="50%">
      <img src="docs/screenshots/page3-deck.png" alt="Desktop Deck Page 3" width="100%" /><br/>
      <sub><b>第 3 页 · 桌面中控台（MPRIS 媒体 / 音量 / 虚拟摄像头 / 快捷宏）</b></sub>
    </td>
    <td align="center" width="50%">
      <img src="docs/screenshots/notification-banner.png" alt="KDE Notification Banner" width="100%" /><br/>
      <sub><b>KDE 桌面通知实时提醒（顶部滑出横幅 + 倒计时条 + 通知记录抽屉）</b></sub>
    </td>
  </tr>
</table>

---

## 架构概览

```mermaid
flowchart LR
  subgraph Linux["Linux 桌面主机"]
    Sys["/proc · hwmon · NVIDIA/AMD GPU"] --> Daemon
    DBus["D-Bus (KDE 通知 / MPRIS / 托盘)"] <--> Daemon
    PW["PipeWire 虚拟麦克风 / 扬声器"] <--> Daemon
    V4L["v4l2loopback (/dev/videoX)"] <-- ffmpeg --> Daemon
    Daemon["DeskPulse Go Daemon<br/>:15954 数据流 · :15955 控制/Web UI"]
    Plasmoid["KDE Plasma 6 部件 / 系统托盘 / Web 设置"] <--> Daemon
  end

  subgraph Phone["Android 副屏客户端"]
    UI["3 页 Canvas 仪表盘<br/>皮肤 · 字体 · 通知横幅"]
    Audio["AudioRecord (VOICE_RECOGNITION)<br/>AudioTrack 48kHz PCM"]
    Cam["Camera2 720P MJPEG"]
  end

  Daemon <== "USB ADB Reverse / LAN Wi-Fi<br/>(32-hex Token 认证)" ==> UI
  Daemon <== "PCM 48kHz" ==> Audio
  Daemon <== "MJPEG" ==> Cam
```

---

## 快速开始

### 1. 一行命令安装服务端（推荐）

支持 **Ubuntu 22.04 / 24.04 / 26.04、Debian 12 / 13、deepin 23 / 25、UOS V25、Arch Linux / CachyOS / Manjaro、Fedora、openSUSE Tumbleweed**：

```bash
curl -fsSL https://raw.githubusercontent.com/gonwe/deskpulse/main/install.sh | bash
```

安装脚本会自动完成：
1. 按当前发行版自动安装缺失的运行依赖（`adb`、`pipewire` / `pw-cat`、`curl`、`unzip`；如需跳过可追加 `-s -- --skip-deps`）。
2. 优先拉取最新 GitHub Release 对应架构（`amd64` / `arm64`）预编译单二进制、Android APK 与 KDE 部件；若无对应 Release 自动回退源码编译。
3. **KDE 与多桌面自动适配**：
   - **KDE Plasma 6**：自动通过 `kpackagetool6` 安装/升级 **DeskPulse** 面板部件并刷新菜单缓存；右键桌面面板 → **添加或管理部件** → 搜索 **DeskPulse** 即可拖入面板。
   - **KDE Plasma 5 / GNOME / Hyprland / XFCE**：自动跳过 Plasma 6 部件，原生 **StatusNotifierItem 系统托盘图标** 与 **内嵌 Web 设置弹窗** 完整可用。
4. 自动注册并启动 `systemd --user` 后台服务（`deskpulse.service`，开机自启）。

> **一键卸载**（默认保留 `~/.config/deskpulse` 配置文件）：
> ```bash
> curl -fsSL https://raw.githubusercontent.com/gonwe/deskpulse/main/install.sh | bash -s -- --uninstall
> ```

### 2. 安装 Android 客户端

手机开启 **USB 调试** 并连接电脑后，任选一种方式安装 APK：

- **方式 A（推荐）**：直接从 [GitHub Releases](https://github.com/gonwe/deskpulse/releases) 或 [Actions 产物](https://github.com/gonwe/deskpulse/actions) 下载 `deskpulse-debug.apk` 并安装：
  ```bash
  adb install -r deskpulse-debug.apk
  ```
- **方式 B（从源码构建）**：
  ```bash
  cd android && gradle assembleDebug
  adb install -r app/build/outputs/apk/debug/app-debug.apk
  ```
  或无 Gradle 时使用独立 Android SDK 35 脚本：`./scripts/build-apk-sdk.sh --install`

安装后，插着 USB 会自动建立 `adb reverse` 隧道并注入配对 Token，运行 `deskpulse launch` 或在托盘点击 **唤醒手机仪表盘** 即可点亮。  
如需 **纯局域网 Wi-Fi 直连**，在手机端点击底部 Wi-Fi 图标，填入 `deskpulse status`（或 Web 设置页）中显示的局域网 IP 和 32 位 Token 即可。

### 3. 启用系统虚拟摄像头（可选）

即使不装任何内核模块，开启手机摄像头后即可在 `http://127.0.0.1:15955/api/cam.mjpg` 或 Web 设置页直接查看 720P 实时画面。  
如需让 Chrome / OBS / 微信 / Zoom 直接识别为系统摄像头（`/dev/videoX`），运行一次辅助脚本加载 `v4l2loopback`（需已安装 `ffmpeg` 和 `v4l2loopback`）：

```bash
./scripts/setup-vcam.sh
```

---

## 常用命令行（CLI）

```bash
deskpulse status                        # 查看在线状态、局域网 IP 与配对 Token
deskpulse settings                      # 打开可视化设置与手机实时预览窗口
deskpulse launch                        # 通过 ADB 唤醒并拉起手机仪表盘
deskpulse mode <auto|usb|wifi|off>      # 切换连接模式
deskpulse preset <minimal|industrial|eva|matrix>  # 一键切换完整风格预设（皮肤+字体+主题）
deskpulse skin <0|1|2|3>                # 切换面板皮肤: 0=极简, 1=工控, 2=EVA, 3=矩阵
deskpulse font <0|1|2>                  # 切换字体风格: 0=默认, 1=EVA, 2=工控
deskpulse light <0|1|2>                 # 切换显示模式: 0=标准, 1=护眼, 2=夜间
deskpulse page <0|1|2>                  # 远程切页: 0=总览, 1=深度监控, 2=桌面中控
deskpulse camera <on|off|front|back>    # 远程开关手机虚拟摄像头或切换前后镜头
deskpulse mic-gain <0.5..6.0>           # 实时调节麦克风软件增益（默认 2.5x，含软限幅）
deskpulse notify-test [标题] [内容]     # 发送一条测试桌面通知到手机
deskpulse rotate <off | min sec>        # 定时切页轮播（例如 rotate 30 60 表示每 30 分钟展示第 2 页 60 秒）
deskpulse city <城市名>                 # 搜索城市并更新天气与 AQI 坐标
deskpulse token [show|rotate]           # 查看或轮换 32 位配对 Token
deskpulse quit                          # 优雅停止后台服务
```

---

## 配置文件说明

配置文件位于 `~/.config/deskpulse/config.json`（首次启动自动生成随机 Token，几乎所有选项都可在 Web 设置页可视化修改并热生效）：

```json
{
  "mode": "auto",
  "device_serial": "",
  "stream_port": 15954,
  "control_port": 15955,
  "allow_lan": true,
  "token": "<auto-generated-32-hex>",
  "host_label": "",
  "net_interface": "",
  "ping_host": "223.5.5.5",
  "camera_device": "",
  "mic_gain": 2.5,
  "weather": {
    "enabled": true,
    "city": "成都",
    "lat": 30.6586,
    "lon": 104.0648
  },
  "quota": {
    "enabled": true,
    "primary": "codex",
    "secondary": "antigravity",
    "command": "",
    "refresh_sec": 60
  },
  "auto_rotate": {
    "enabled": true,
    "interval_min": 30,
    "stay_sec": 60
  },
  "night_schedule": {
    "enabled": false,
    "start": "22:00",
    "end": "07:30",
    "day_light": 1
  },
  "notify": {
    "enabled": true,
    "sound": true,
    "display_sec": 8,
    "min_urgency": 0,
    "respect_dnd": true,
    "ignore_apps": []
  },
  "macros": [
    { "label": "打开终端", "command": "konsole" }
  ]
}
```

- **自定义 AI 额度脚本**：将 `quota.primary` 设为 `"command"`，并配置 `quota.command` 输出单行 JSON：`{"label":"MYAI","window":"剩余额度","remaining":80,"resets_at":0}`。
- **自定义第 3 页桌面宏**：在 `macros` 数组中配置最多 4 个 `{ "label", "command" }` 即可替换默认快捷按钮。

---

## 仓库结构

```text
deskpulse/
├── daemon/                    # 纯 Go 守护进程 + CLI（零 CGo，仅依赖 godbus/dbus/v5）
│   ├── cmd/deskpulse/         # CLI 与主服务入口
│   └── internal/
│       ├── adb/               # USB/Wi-Fi ADB 隧道管理与自动唤醒
│       ├── audio/             # PipeWire 双向 PCM 音频桥 + 软限幅增益
│       ├── camera/            # MJPEG 接收、HTTP 预览流与 v4l2loopback 推流
│       ├── config/            # 配置持久化与热更新
│       ├── control/           # MPRIS 媒体控制、音量与桌面快捷动作
│       ├── metrics/           # CPU/GPU/传感器/磁盘/网络/天气/AQI/AI 额度采集
│       ├── notify/            # D-Bus KDE / freedesktop 桌面通知监听与过滤
│       ├── server/            # TCP 实时推送流、本地 HTTP API 与内嵌 Web 设置页
│       └── tray/              # Linux StatusNotifierItem + DBusMenu 原生托盘
├── android/                   # 标准 Gradle Android 客户端（Java 17, minSdk 28, targetSdk 35）
├── kde-plasmoid/              # KDE Plasma 6 面板部件（QML6 + Kirigami）
├── scripts/                   # systemd 服务单元、虚拟摄像头配置与本地编译脚本
├── docs/screenshots/          # 实机截图
├── install.sh                 # 跨发行版一行命令安装/卸载脚本
└── .github/workflows/         # GitHub Actions CI & Release 自动化构建
```

---

## 从源码构建

```bash
git clone https://github.com/gonwe/deskpulse.git
cd deskpulse

# 1. 运行单元测试并从本地源码安装（自动安装二进制、systemd 服务与 KDE Plasma 6 部件）
(cd daemon && go test -v ./...)
./install.sh --local

# 2. 编译并安装 Android APK（需要 JDK 17 + Android SDK 35）
(cd android && gradle assembleDebug)
adb install -r android/app/build/outputs/apk/debug/app-debug.apk
```

---

## 常见问题（FAQ）

<details>
<summary><b>1. 手机当桌面麦克风时，如何调节收音大小？</b></summary>

DeskPulse 手机端采用 `VOICE_RECOGNITION` 远场拾音通路，服务端默认叠加 `2.5×`（约 `+8 dB`）带 `tanh` 软限幅的增益，防止大声说话削波破音。  
可在 **Web 设置页** 拖动「麦克风增益」滑块（`0.5×~6.0×`）并观察实时 `dBFS` 电平，或直接运行 `deskpulse mic-gain 3.0`。
</details>

<details>
<summary><b>2. KDE 开启「勿扰模式」后手机还会弹窗提醒吗？</b></summary>

默认开启 `respect_dnd: true`：当 KDE 处于勿扰模式（`org.freedesktop.Notifications.Inhibited == true`）时，普通与低优先级通知会自动暂停转发，仅紧急通知放行。手机切到「夜间」显示模式时也会自动关闭提示音与震动。
</details>

<details>
<summary><b>3. 长期亮屏会不会烧屏？</b></summary>

DeskPulse 内置四重防烧屏保护：
1. 每 5 分钟触发一次不易察觉的像素微位移（OLED Pixel Shift）；
2. 定时自动切页轮播（默认每 30 分钟切到第 2 页停留 60 秒后返回）；
3. 三档低亮配色（护眼 / 夜间）+ 分时段自动夜间模式；
4. 纯深色低像素占比设计。
</details>

<details>
<summary><b>4. 非 KDE 桌面（GNOME / Hyprland / XFCE）能用吗？</b></summary>

完全可以。安装脚本会自动跳过 KDE Plasma 6 面板部件；系统托盘（`StatusNotifierItem`）、内嵌 Web 设置与手机预览页（`http://127.0.0.1:15955/`）、D-Bus 桌面通知转发、PipeWire 虚拟音视频和 CLI 在主流 Linux 桌面均可正常工作。
</details>

---

## 安全、字体声明与开源协议

- **安全设计**：代码库不含任何个人设备序列号、密钥或签名证书；TCP 数据流认证采用常量时间比对（`subtle.ConstantTimeCompare`）；HTTP 控制 API 仅监听 `127.0.0.1`。
- **内置开源字体**（均遵循 **SIL Open Font License 1.1**，详见 [OFL.txt](android/app/src/main/assets/fonts/OFL.txt)）：
  - [Anton](https://fonts.google.com/specimen/Anton) · [Chakra Petch](https://fonts.google.com/specimen/Chakra+Petch) · [Share Tech Mono](https://fonts.google.com/specimen/Share+Tech+Mono) · [ZCOOL QingKe HuangYou（站酷庆科黄油体）](https://fonts.google.com/specimen/ZCOOL+QingKe+HuangYou) · Eva-Ming-SC
- **开源协议**：[MIT License](LICENSE)
