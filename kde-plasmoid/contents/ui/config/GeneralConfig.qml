import QtQuick
import QtQuick.Controls as QQC2
import QtQuick.Layouts
import org.kde.kirigami as Kirigami
import org.kde.kcmutils as KCM

KCM.SimpleKCM {
    id: configPage

    property alias cfg_apiBase: apiBaseField.text
    property alias cfg_pollIntervalSec: pollSpin.value
    property alias cfg_showBatteryInPanel: showBatCheck.checked

    property string daemonStatusMsg: ""

    function apiUrl(path) {
        return (apiBaseField.text || "http://127.0.0.1:15955").replace(/\/+$/, "") + path
    }

    function fetchDaemonConfig() {
        const xhr = new XMLHttpRequest()
        xhr.open("GET", apiUrl("/api/config"))
        xhr.onreadystatechange = function() {
            if (xhr.readyState !== XMLHttpRequest.DONE) return
            if (xhr.status === 200) {
                try {
                    const cfg = JSON.parse(xhr.responseText)
                    if (cfg.weather) {
                        cityField.text = cfg.weather.city || ""
                        latField.text = String(cfg.weather.lat || "")
                        lonField.text = String(cfg.weather.lon || "")
                    }
                    if (cfg.quota) {
                        quotaEnabledCheck.checked = Boolean(cfg.quota.enabled)
                    }
                    allowLanCheck.checked = Boolean(cfg.allow_lan)
                    hostLabelField.text = cfg.host_label || ""
                } catch (e) {}
            }
        }
        xhr.send()
    }

    function lookupCity() {
        if (!cityField.text.trim()) return
        daemonStatusMsg = "正在查询城市坐标..."
        const xhr = new XMLHttpRequest()
        xhr.open("GET", apiUrl("/api/geocode?q=" + encodeURIComponent(cityField.text.trim())))
        xhr.onreadystatechange = function() {
            if (xhr.readyState !== XMLHttpRequest.DONE) return
            if (xhr.status === 200) {
                try {
                    const res = JSON.parse(xhr.responseText)
                    if (res.results && res.results.length > 0) {
                        const top = res.results[0]
                        cityField.text = top.name
                        latField.text = String(top.latitude)
                        lonField.text = String(top.longitude)
                        daemonStatusMsg = "已找到：" + top.name + " (" + top.country + ")"
                        return
                    }
                } catch (e) {}
            }
            daemonStatusMsg = "未找到城市，请检查网络或服务是否运行"
        }
        xhr.send()
    }

    function saveDaemonConfig() {
        const payload = {
            host_label: hostLabelField.text.trim(),
            allow_lan: allowLanCheck.checked,
            weather: {
                enabled: cityField.text.trim().length > 0,
                city: cityField.text.trim(),
                lat: parseFloat(latField.text) || 0,
                lon: parseFloat(lonField.text) || 0
            },
            quota: {
                enabled: quotaEnabledCheck.checked,
                primary: "codex",
                secondary: "antigravity",
                refresh_sec: 60
            }
        }
        const xhr = new XMLHttpRequest()
        xhr.open("POST", apiUrl("/api/config"))
        xhr.setRequestHeader("Content-Type", "application/json")
        xhr.onreadystatechange = function() {
            if (xhr.readyState !== XMLHttpRequest.DONE) return
            daemonStatusMsg = xhr.status === 200 ? "已保存并应用到 DeskPulse 服务" : "保存失败，请确认服务正在运行"
        }
        xhr.send(JSON.stringify(payload))
    }

    Component.onCompleted: fetchDaemonConfig()

    Kirigami.FormLayout {
        QQC2.TextField {
            id: apiBaseField
            Kirigami.FormData.label: "本地控制 API："
            placeholderText: "http://127.0.0.1:15955"
        }

        QQC2.SpinBox {
            id: pollSpin
            Kirigami.FormData.label: "状态刷新间隔（秒）："
            from: 1
            to: 30
        }

        QQC2.CheckBox {
            id: showBatCheck
            Kirigami.FormData.label: "面板栏显示："
            text: "显示手机电量百分比"
        }

        Kirigami.Separator {
            Kirigami.FormData.isSection: true
            Kirigami.FormData.label: "DeskPulse 服务端配置"
        }

        QQC2.TextField {
            id: hostLabelField
            Kirigami.FormData.label: "自定义主机名："
            placeholderText: "留空则使用系统主机名"
        }

        RowLayout {
            Kirigami.FormData.label: "天气城市："
            QQC2.TextField {
                id: cityField
                placeholderText: "例如：北京 / Shanghai"
            }
            QQC2.Button {
                text: "查坐标"
                onClicked: configPage.lookupCity()
            }
        }

        RowLayout {
            Kirigami.FormData.label: "经纬度："
            QQC2.TextField {
                id: latField
                placeholderText: "纬度"
                Layout.preferredWidth: 100
            }
            QQC2.TextField {
                id: lonField
                placeholderText: "经度"
                Layout.preferredWidth: 100
            }
        }

        QQC2.CheckBox {
            id: quotaEnabledCheck
            Kirigami.FormData.label: "可选模块："
            text: "显示 AI 额度卡片（Codex / Antigravity）"
        }

        QQC2.CheckBox {
            id: allowLanCheck
            Kirigami.FormData.label: "局域网直连："
            text: "允许手机通过 Wi-Fi 直连（修改后需重启服务）"
        }

        RowLayout {
            QQC2.Button {
                text: "应用到服务端"
                icon.name: "document-save"
                onClicked: configPage.saveDaemonConfig()
            }
            QQC2.Label {
                text: configPage.daemonStatusMsg
                opacity: 0.8
            }
        }
    }
}
