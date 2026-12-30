import QtQuick
import QtQuick.Controls as QQC2
import QtQuick.Layouts
import org.kde.kirigami as Kirigami
import org.kde.plasma.plasmoid

PlasmoidItem {
    id: root

    property bool daemonOnline: false
    property var statusData: ({})
    property string feedbackMsg: ""
    property bool busy: false
    property bool showPairing: false
    property bool showPreview: false
    property int previewSeq: 0

    readonly property string apiBase: (Plasmoid.configuration.apiBase || "http://127.0.0.1:15955").replace(/\/+$/, "")
    readonly property int pollMs: Math.max(1, Plasmoid.configuration.pollIntervalSec || 3) * 1000

    readonly property var clientInfo: statusData.client || ({})
    readonly property var adbInfo: statusData.adb || ({})
    readonly property var sysInfo: statusData.sys || ({})
    readonly property var wxInfo: statusData.wx || null
    readonly property string currentMode: statusData.mode || "auto"
    readonly property bool phoneConnected: Boolean(daemonOnline && clientInfo.connected)
    readonly property string routeText: clientInfo.route || adbInfo.active_route || ""
    readonly property int phoneBattery: (clientInfo.battery !== undefined && clientInfo.battery !== null) ? clientInfo.battery : -1
    readonly property int currentLight: (clientInfo.light !== undefined && clientInfo.light !== null) ? clientInfo.light : 1
    readonly property int currentFont: (clientInfo.font !== undefined && clientInfo.font !== null) ? clientInfo.font : 0
    readonly property int currentSkin: (clientInfo.skin !== undefined && clientInfo.skin !== null) ? clientInfo.skin : 0
    readonly property bool micOn: Boolean(clientInfo.mic)
    readonly property bool speakerOn: Boolean(clientInfo.speaker)
    readonly property bool camOn: Boolean(clientInfo.cam_active)
    readonly property var lanIps: statusData.lanIps || []
    readonly property string pairToken: statusData.token || ""
    readonly property int streamPort: statusData.streamPort || 15954

    readonly property color accentOk: "#4CAF50"
    readonly property color accentWarn: "#FF9800"
    readonly property color cardBg: Qt.rgba(Kirigami.Theme.textColor.r, Kirigami.Theme.textColor.g, Kirigami.Theme.textColor.b, 0.06)

    switchWidth: Kirigami.Units.gridUnit * 16
    switchHeight: Kirigami.Units.gridUnit * 16

    function request(method, path, payload, onDone) {
        const xhr = new XMLHttpRequest()
        xhr.open(method, root.apiBase + path)
        xhr.timeout = 4000
        if (payload !== null && payload !== undefined) {
            xhr.setRequestHeader("Content-Type", "application/json")
        }
        xhr.onreadystatechange = function() {
            if (xhr.readyState !== XMLHttpRequest.DONE)
                return
            let parsed = null
            try {
                parsed = JSON.parse(xhr.responseText || "{}")
            } catch (e) {
                parsed = null
            }
            if (onDone) {
                onDone(xhr.status >= 200 && xhr.status < 300, parsed, xhr.status)
            }
        }
        xhr.ontimeout = function() {
            if (onDone) onDone(false, null, 0)
        }
        xhr.onerror = function() {
            if (onDone) onDone(false, null, 0)
        }
        xhr.send(payload !== null && payload !== undefined ? JSON.stringify(payload) : null)
    }

    function refreshStatus() {
        request("GET", "/api/status", null, function(ok, data) {
            if (ok && data && data.ok) {
                root.daemonOnline = true
                root.statusData = data
            } else {
                root.daemonOnline = false
            }
        })
    }

    function showToast(msg) {
        root.feedbackMsg = msg
        toastTimer.restart()
    }

    function setMode(mode) {
        root.busy = true
        request("POST", "/api/mode", { mode: mode }, function(ok, data) {
            root.busy = false
            if (ok) {
                showToast("已切换模式：" + mode.toUpperCase())
                refreshStatus()
            } else {
                showToast("切换失败：" + ((data && data.error) || "无法连接服务"))
            }
        })
    }

    function launchPanel() {
        root.busy = true
        request("POST", "/api/launch", {}, function(ok, data) {
            root.busy = false
            if (ok) {
                showToast("已唤醒手机仪表盘")
                refreshStatus()
            } else {
                showToast("唤醒失败：" + ((data && data.error) || "未检测到 ADB 设备"))
            }
        })
    }

    function setLight(lightIndex) {
        const names = ["标准", "护眼", "夜间"]
        request("POST", "/api/light", { light: lightIndex }, function(ok) {
            if (ok) {
                showToast("显示模式：" + names[lightIndex])
                refreshStatus()
            } else {
                showToast("切换显示模式失败")
            }
        })
    }

    function setFont(fontIndex) {
        const names = ["默认", "EVA 风格", "工控风格"]
        request("POST", "/api/font", { font: fontIndex }, function(ok) {
            if (ok) {
                showToast("字体风格：" + names[fontIndex])
                refreshStatus()
            } else {
                showToast("切换字体失败")
            }
        })
    }

    function setSkin(skinIndex) {
        const names = ["极简", "工控 HMI", "EVA NERV", "矩阵终端"]
        request("POST", "/api/skin", { skin: skinIndex }, function(ok) {
            if (ok) {
                showToast("面板皮肤：" + names[skinIndex])
                refreshStatus()
            } else {
                showToast("切换皮肤失败")
            }
        })
    }

    function toggleCamera() {
        const next = !root.camOn
        request("POST", "/api/camera", { on: next }, function(ok) {
            if (ok) {
                showToast(next ? "正在开启手机摄像头" : "已关闭手机摄像头")
                refreshStatus()
            } else {
                showToast("摄像头切换失败")
            }
        })
    }

    function quitDaemon() {
        root.busy = true
        request("POST", "/api/quit", {}, function(ok) {
            root.busy = false
            if (ok) {
                showToast("已请求关闭 DeskPulse 服务")
                root.daemonOnline = false
            } else {
                showToast("关闭服务失败")
            }
        })
    }

    function openWebSettings() {
        Qt.openUrlExternally(root.apiBase + "/")
    }

    function copyText(str) {
        clipboardHelper.text = str
        clipboardHelper.selectAll()
        clipboardHelper.copy()
        showToast("已复制到剪贴板")
    }

    TextEdit {
        id: clipboardHelper
        visible: false
    }

    Timer {
        id: pollTimer
        interval: root.pollMs
        running: true
        repeat: true
        triggeredOnStart: true
        onTriggered: {
            root.refreshStatus()
            if (root.expanded && root.showPreview && root.daemonOnline) {
                root.previewSeq += 1
            }
        }
    }

    Timer {
        id: toastTimer
        interval: 3000
        onTriggered: root.feedbackMsg = ""
    }

    toolTipMainText: "DeskPulse 手机仪表盘"
    toolTipSubText: {
        if (!daemonOnline) return "电脑端服务未运行（systemctl --user start deskpulse）"
        if (phoneConnected) {
            let s = "已连接 (" + (routeText || "USB") + ")"
            if (phoneBattery >= 0) s += " · 电量 " + phoneBattery + "%"
            if (micOn) s += " · 麦克风开"
            if (speakerOn) s += " · 扬声器开"
            return s
        }
        return "服务运行中 (" + currentMode + ") · 等待手机连接"
    }

    compactRepresentation: MouseArea {
        id: compactRoot
        implicitWidth: compactRow.implicitWidth + Kirigami.Units.smallSpacing * 2
        implicitHeight: compactRow.implicitHeight
        Layout.minimumWidth: compactRow.implicitWidth + Kirigami.Units.smallSpacing * 2
        Layout.preferredWidth: compactRow.implicitWidth + Kirigami.Units.smallSpacing * 2
        hoverEnabled: true
        onClicked: root.expanded = !root.expanded

        RowLayout {
            id: compactRow
            anchors.centerIn: parent
            spacing: Kirigami.Units.smallSpacing

            Kirigami.Icon {
                source: Qt.resolvedUrl("../icons/deskpulse-symbolic.svg")
                isMask: true
                color: !root.daemonOnline ? Kirigami.Theme.negativeTextColor
                     : root.phoneConnected ? root.accentOk
                     : Kirigami.Theme.textColor
                Layout.preferredWidth: Kirigami.Units.iconSizes.smallMedium
                Layout.preferredHeight: Kirigami.Units.iconSizes.smallMedium
            }

            QQC2.Label {
                visible: root.phoneConnected || !root.daemonOnline
                text: {
                    if (!root.daemonOnline) return "离线"
                    let txt = root.routeText || "USB"
                    if (Plasmoid.configuration.showBatteryInPanel && root.phoneBattery >= 0) {
                        txt += " " + root.phoneBattery + "%"
                    }
                    return txt
                }
                font.pixelSize: Math.max(10, Kirigami.Theme.smallFont.pixelSize)
                color: !root.daemonOnline ? Kirigami.Theme.negativeTextColor : Kirigami.Theme.textColor
            }

            Kirigami.Icon {
                visible: root.phoneConnected && root.micOn
                source: "audio-input-microphone"
                Layout.preferredWidth: Kirigami.Units.iconSizes.small
                Layout.preferredHeight: Kirigami.Units.iconSizes.small
            }

            Kirigami.Icon {
                visible: root.phoneConnected && root.speakerOn
                source: "audio-volume-high"
                Layout.preferredWidth: Kirigami.Units.iconSizes.small
                Layout.preferredHeight: Kirigami.Units.iconSizes.small
            }
        }
    }

    fullRepresentation: Item {
        Layout.minimumWidth: Kirigami.Units.gridUnit * 20
        Layout.minimumHeight: Kirigami.Units.gridUnit * 18
        Layout.preferredWidth: Kirigami.Units.gridUnit * 22
        Layout.preferredHeight: contentCol.implicitHeight + Kirigami.Units.largeSpacing * 2

        ColumnLayout {
            id: contentCol
            anchors.fill: parent
            anchors.margins: Kirigami.Units.largeSpacing
            spacing: Kirigami.Units.mediumSpacing

            // Header
            RowLayout {
                Layout.fillWidth: true
                spacing: Kirigami.Units.smallSpacing

                Kirigami.Icon {
                    source: Qt.resolvedUrl("../icons/deskpulse-symbolic.svg")
                    isMask: true
                    color: root.phoneConnected ? root.accentOk : Kirigami.Theme.textColor
                    Layout.preferredWidth: Kirigami.Units.iconSizes.medium
                    Layout.preferredHeight: Kirigami.Units.iconSizes.medium
                }

                ColumnLayout {
                    Layout.fillWidth: true
                    spacing: 1
                    QQC2.Label {
                        text: "DeskPulse"
                        font.bold: true
                        font.pointSize: Kirigami.Theme.defaultFont.pointSize + 1
                    }
                    QQC2.Label {
                        text: {
                            if (!root.daemonOnline) return "服务未连接 (" + root.apiBase + ")"
                            if (root.phoneConnected) {
                                let info = (root.adbInfo.active_model || "Android 手机") + " · " + (root.routeText || "USB")
                                if (root.phoneBattery >= 0) info += " · " + root.phoneBattery + "%"
                                return info
                            }
                            if (root.adbInfo.devices && root.adbInfo.devices.length > 0) {
                                return "已发现 ADB 设备 · 等待启动仪表盘"
                            }
                            return "服务运行中 · 等待手机接入"
                        }
                        opacity: 0.72
                        font.pointSize: Kirigami.Theme.smallFont.pointSize
                        elide: Text.ElideRight
                        Layout.fillWidth: true
                    }
                }

                QQC2.ToolButton {
                    icon.name: "view-refresh"
                    QQC2.ToolTip.text: "刷新状态"
                    QQC2.ToolTip.visible: hovered
                    onClicked: root.refreshStatus()
                }
            }

            // Primary action: Launch / Wake Dashboard
            RowLayout {
                Layout.fillWidth: true
                spacing: Kirigami.Units.smallSpacing

                QQC2.Button {
                    Layout.fillWidth: true
                    enabled: root.daemonOnline && !root.busy && root.currentMode !== "off"
                    icon.name: "media-playback-start"
                    text: root.phoneConnected ? "重新唤醒仪表盘" : "启动手机仪表盘 (ADB)"
                    highlighted: true
                    onClicked: root.launchPanel()
                }

                QQC2.Button {
                    enabled: root.daemonOnline
                    icon.name: "view-preview"
                    text: root.showPreview ? "收起预览" : "预览画面"
                    checkable: true
                    checked: root.showPreview
                    onClicked: {
                        root.showPreview = !root.showPreview
                        if (root.showPreview) root.previewSeq += 1
                    }
                }
            }

            // Collapsible Live Phone Screen Preview
            Rectangle {
                visible: root.showPreview && root.daemonOnline
                Layout.fillWidth: true
                implicitHeight: Math.round(width * 9 / 20)
                radius: Kirigami.Units.smallSpacing
                color: "#0a0b09"
                border.color: Qt.rgba(Kirigami.Theme.textColor.r, Kirigami.Theme.textColor.g, Kirigami.Theme.textColor.b, 0.2)
                border.width: 1
                clip: true

                Image {
                    anchors.fill: parent
                    anchors.margins: 2
                    fillMode: Image.PreserveAspectFit
                    cache: false
                    asynchronous: true
                    source: root.showPreview && root.daemonOnline
                            ? (root.apiBase + "/api/preview.png?seq=" + root.previewSeq)
                            : ""
                }
            }

            // Connection Mode card
            Rectangle {
                Layout.fillWidth: true
                implicitHeight: modeBox.implicitHeight + Kirigami.Units.mediumSpacing * 2
                radius: Kirigami.Units.smallSpacing
                color: root.cardBg

                ColumnLayout {
                    id: modeBox
                    anchors.fill: parent
                    anchors.margins: Kirigami.Units.mediumSpacing
                    spacing: Kirigami.Units.smallSpacing

                    QQC2.Label {
                        text: "连接模式"
                        font.bold: true
                        font.pointSize: Kirigami.Theme.smallFont.pointSize
                        opacity: 0.8
                    }

                    RowLayout {
                        Layout.fillWidth: true
                        spacing: 4

                        Repeater {
                            model: [
                                { id: "auto", label: "自动" },
                                { id: "usb", label: "仅 USB" },
                                { id: "wifi", label: "仅无线" },
                                { id: "off", label: "停用" }
                            ]
                            delegate: QQC2.Button {
                                Layout.fillWidth: true
                                enabled: root.daemonOnline && !root.busy
                                text: modelData.label
                                checkable: true
                                checked: root.currentMode === modelData.id
                                onClicked: root.setMode(modelData.id)
                            }
                        }
                    }
                }
            }

            // Display Theme & Audio card
            Rectangle {
                Layout.fillWidth: true
                implicitHeight: displayBox.implicitHeight + Kirigami.Units.mediumSpacing * 2
                radius: Kirigami.Units.smallSpacing
                color: root.cardBg

                ColumnLayout {
                    id: displayBox
                    anchors.fill: parent
                    anchors.margins: Kirigami.Units.mediumSpacing
                    spacing: Kirigami.Units.smallSpacing

                    QQC2.Label {
                        text: "手机显示模式"
                        font.bold: true
                        font.pointSize: Kirigami.Theme.smallFont.pointSize
                        opacity: 0.8
                    }

                    RowLayout {
                        Layout.fillWidth: true
                        spacing: 4

                        Repeater {
                            model: [
                                { id: 0, label: "标准" },
                                { id: 1, label: "护眼" },
                                { id: 2, label: "夜间" }
                            ]
                            delegate: QQC2.Button {
                                Layout.fillWidth: true
                                enabled: root.daemonOnline
                                text: modelData.label
                                checkable: true
                                checked: root.currentLight === modelData.id
                                onClicked: root.setLight(modelData.id)
                            }
                        }
                    }

                    QQC2.Label {
                        text: "手机字体"
                        font.bold: true
                        font.pointSize: Kirigami.Theme.smallFont.pointSize
                        opacity: 0.8
                    }

                    RowLayout {
                        Layout.fillWidth: true
                        spacing: 4

                        Repeater {
                            model: [
                                { id: 0, label: "默认" },
                                { id: 1, label: "EVA" },
                                { id: 2, label: "工控" }
                            ]
                            delegate: QQC2.Button {
                                Layout.fillWidth: true
                                enabled: root.daemonOnline
                                text: modelData.label
                                checkable: true
                                checked: root.currentFont === modelData.id
                                onClicked: root.setFont(modelData.id)
                            }
                        }
                    }

                    QQC2.Label {
                        text: "面板皮肤"
                        font.bold: true
                        font.pointSize: Kirigami.Theme.smallFont.pointSize
                        opacity: 0.8
                    }

                    RowLayout {
                        Layout.fillWidth: true
                        spacing: 4

                        Repeater {
                            model: [
                                { id: 0, label: "极简" },
                                { id: 1, label: "工控" },
                                { id: 2, label: "EVA" },
                                { id: 3, label: "矩阵" }
                            ]
                            delegate: QQC2.Button {
                                Layout.fillWidth: true
                                enabled: root.daemonOnline
                                text: modelData.label
                                checkable: true
                                checked: root.currentSkin === modelData.id
                                onClicked: root.setSkin(modelData.id)
                            }
                        }
                    }

                    RowLayout {
                        Layout.fillWidth: true
                        spacing: Kirigami.Units.mediumSpacing
                        QQC2.Label {
                            text: "麦：" + (root.micOn ? "开" : "关")
                            color: root.micOn ? root.accentOk : Kirigami.Theme.disabledTextColor
                            font.pointSize: Kirigami.Theme.smallFont.pointSize
                        }
                        QQC2.Label {
                            text: "扬声器：" + (root.speakerOn ? "开" : "关")
                            color: root.speakerOn ? root.accentOk : Kirigami.Theme.disabledTextColor
                            font.pointSize: Kirigami.Theme.smallFont.pointSize
                        }
                        Item { Layout.fillWidth: true }
                        QQC2.Button {
                            enabled: root.daemonOnline && root.phoneConnected
                            text: root.camOn ? "关摄像头" : "开摄像头"
                            highlighted: root.camOn
                            onClicked: root.toggleCamera()
                        }
                    }
                }
            }

            // Live PC metrics preview
            Rectangle {
                visible: root.daemonOnline && root.sysInfo && root.sysInfo.ram_total_gb > 0
                Layout.fillWidth: true
                implicitHeight: metricsRow.implicitHeight + Kirigami.Units.mediumSpacing * 2
                radius: Kirigami.Units.smallSpacing
                color: root.cardBg

                RowLayout {
                    id: metricsRow
                    anchors.fill: parent
                    anchors.margins: Kirigami.Units.mediumSpacing
                    spacing: Kirigami.Units.mediumSpacing

                    QQC2.Label {
                        text: "CPU " + Math.round(root.sysInfo.cpu || 0) + "%" +
                              (root.sysInfo.cpu_temp ? (" (" + Math.round(root.sysInfo.cpu_temp) + "°C)") : "")
                        font.pointSize: Kirigami.Theme.smallFont.pointSize
                    }
                    QQC2.Label {
                        text: "内存 " + Number(root.sysInfo.ram_used_gb || 0).toFixed(1) + "/" + Math.round(root.sysInfo.ram_total_gb || 0) + "G"
                        font.pointSize: Kirigami.Theme.smallFont.pointSize
                    }
                    Item { Layout.fillWidth: true }
                    QQC2.Label {
                        visible: root.wxInfo !== null && root.wxInfo.city !== undefined
                        text: root.wxInfo ? (root.wxInfo.city + " " + root.wxInfo.temp + "°") : ""
                        font.pointSize: Kirigami.Theme.smallFont.pointSize
                        opacity: 0.8
                    }
                }
            }

            // LAN Wi-Fi Pairing details toggle
            QQC2.Button {
                Layout.fillWidth: true
                flat: true
                text: root.showPairing ? "隐藏局域网 Wi-Fi 配对信息 ▲" : "查看局域网 Wi-Fi 配对信息 ▼"
                onClicked: root.showPairing = !root.showPairing
            }

            Rectangle {
                visible: root.showPairing && root.daemonOnline
                Layout.fillWidth: true
                implicitHeight: pairCol.implicitHeight + Kirigami.Units.mediumSpacing * 2
                radius: Kirigami.Units.smallSpacing
                color: root.cardBg

                ColumnLayout {
                    id: pairCol
                    anchors.fill: parent
                    anchors.margins: Kirigami.Units.mediumSpacing
                    spacing: Kirigami.Units.smallSpacing

                    RowLayout {
                        Layout.fillWidth: true
                        QQC2.Label {
                            text: "局域网 IP：" + (root.lanIps.length > 0 ? root.lanIps.join(", ") : "未检测到") + ":" + root.streamPort
                            font.pointSize: Kirigami.Theme.smallFont.pointSize
                            elide: Text.ElideRight
                            Layout.fillWidth: true
                        }
                        QQC2.ToolButton {
                            visible: root.lanIps.length > 0
                            icon.name: "edit-copy"
                            QQC2.ToolTip.text: "复制 IP"
                            QQC2.ToolTip.visible: hovered
                            onClicked: root.copyText(root.lanIps[0])
                        }
                    }

                    RowLayout {
                        Layout.fillWidth: true
                        QQC2.Label {
                            text: "Token：" + (root.pairToken.length > 12 ? (root.pairToken.slice(0, 12) + "…") : root.pairToken)
                            font.family: "monospace"
                            font.pointSize: Kirigami.Theme.smallFont.pointSize
                            Layout.fillWidth: true
                        }
                        QQC2.Button {
                            text: "复制 Token"
                            onClicked: root.copyText(root.pairToken)
                        }
                    }
                }
            }

            // Footer quick links: Settings Web UI & Quit Daemon
            RowLayout {
                Layout.fillWidth: true
                spacing: Kirigami.Units.smallSpacing

                QQC2.Button {
                    Layout.fillWidth: true
                    enabled: root.daemonOnline
                    icon.name: "configure"
                    text: "打开设置面板"
                    onClicked: root.openWebSettings()
                }

                QQC2.Button {
                    enabled: root.daemonOnline && !root.busy
                    icon.name: "application-exit"
                    text: "关闭服务"
                    onClicked: root.quitDaemon()
                }
            }

            QQC2.Label {
                visible: root.feedbackMsg.length > 0
                Layout.fillWidth: true
                text: root.feedbackMsg
                horizontalAlignment: Text.AlignHCenter
                color: Kirigami.Theme.highlightColor
                font.pointSize: Kirigami.Theme.smallFont.pointSize
            }
        }
    }
}
