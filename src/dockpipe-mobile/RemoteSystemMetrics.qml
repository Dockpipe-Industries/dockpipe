import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

ScrollView {
    id: panel

    required property var theme
    required property string machineName
    property var sample: null
    property var history: []
    property var cpuBaseline: null

    readonly property var metrics: sample ? sample.resources || {} : ({})
    readonly property var latest: history.length ? history[history.length - 1] : null

    contentWidth: availableWidth
    clip: true
    ScrollBar.horizontal.policy: ScrollBar.AlwaysOff

    function reset() {
        sample = null
        history = []
        cpuBaseline = null
    }

    function record(next) {
        if (!next) {
            reset()
            return
        }

        sample = next
        const system = metrics
        const time = next.captured_ms
        if (!system.boot_id || !Number.isFinite(system.cpu_total)
            || !Number.isFinite(system.cpu_idle) || !Number.isFinite(time) || time <= 0) {
            cpuBaseline = null
            history = []
            return
        }

        const previous = cpuBaseline
        const current = { boot: system.boot_id, time: time, total: system.cpu_total, idle: system.cpu_idle }
        if (!previous || current.boot !== previous.boot || current.time < previous.time) {
            history = []
            cpuBaseline = current
            return
        }
        if (current.time === previous.time)
            return

        const elapsed = current.total - previous.total
        const idle = current.idle - previous.idle
        cpuBaseline = current
        if (elapsed <= 0 || idle < 0 || idle > elapsed) {
            history = []
            return
        }

        const recent = history.filter(point => point.time >= current.time - 60000)
        history = recent.concat({ time: current.time, usage: (elapsed - idle) / elapsed }).slice(-60)
    }

    function bytes(value, capacity) {
        const units = [qsTr("B"), qsTr("KiB"), qsTr("MiB"), qsTr("GiB"), qsTr("TiB")]
        const showCapacity = capacity !== undefined
        let scale = showCapacity ? capacity : value
        let index = 0
        while (scale >= 1024 && index < units.length - 1) {
            scale /= 1024
            ++index
        }

        const precision = index > 0 && (!showCapacity || scale < 100) ? 1 : 0
        const amount = (value / Math.pow(1024, index)).toLocaleString(Qt.locale(), "f", precision)
        if (showCapacity) {
            const limit = scale.toLocaleString(Qt.locale(), "f", precision)
            return qsTr("%1 of %2 %3 used").arg(amount).arg(limit).arg(units[index])
        }
        return qsTr("%1 %2").arg(amount).arg(units[index])
    }

    function uptime(seconds) {
        const hours = Math.floor(seconds / 3600)
        const minutes = Math.floor(seconds / 60) % 60
        return hours >= 24 ? qsTr("%1 d %2 h").arg(Math.floor(hours / 24)).arg(hours % 24)
            : hours > 0 ? qsTr("%1 h %2 min").arg(hours).arg(minutes)
            : qsTr("%1 min").arg(minutes)
    }

    ColumnLayout {
        width: panel.availableWidth
        spacing: 20
        visible: panel.sample !== null

        Label {
            Layout.fillWidth: true
            visible: text.length > 0
            text: panel.machineName
            textFormat: Text.PlainText
            elide: Text.ElideMiddle
            color: panel.theme.mutedColor
        }

        Pane {
            Layout.fillWidth: true
            padding: 16
            background: Rectangle {
                radius: 16
                color: panel.theme.surfaceColor
            }

            contentItem: ColumnLayout {
                spacing: 9

                RowLayout {
                    Layout.fillWidth: true

                    Label {
                        text: qsTr("CPU utilization")
                        color: panel.theme.textColor
                        font.weight: Font.DemiBold
                        Accessible.role: Accessible.Heading
                    }

                    Label {
                        Layout.fillWidth: true
                        horizontalAlignment: Text.AlignRight
                        text: panel.metrics.logical_cpus === 1 ? qsTr("1 logical core")
                              : panel.metrics.logical_cpus > 1 ? qsTr("%n logical cores", "", panel.metrics.logical_cpus) : ""
                        color: panel.theme.mutedColor
                        font.pointSize: 10
                    }
                }

                Label {
                    Layout.fillWidth: true
                    text: panel.latest ? qsTr("%1%").arg(Math.round(panel.latest.usage * 100)) : "—"
                    color: panel.theme.textColor
                    font.pointSize: 36
                    font.weight: Font.Medium
                    Accessible.name: panel.latest ? qsTr("CPU utilization %1").arg(text) : qsTr("CPU utilization unavailable")
                }

                Label {
                    Layout.fillWidth: true
                    visible: panel.latest === null
                    text: panel.cpuBaseline ? qsTr("Waiting for the next CPU sample")
                        : qsTr("This machine did not report CPU utilization")
                    color: panel.theme.mutedColor
                    wrapMode: Text.Wrap
                    font.pointSize: 10
                }

                RowLayout {
                    Layout.fillWidth: true
                    visible: panel.cpuBaseline !== null
                    spacing: 8

                    Canvas {
                        id: chart
                        Layout.fillWidth: true
                        Layout.preferredHeight: panel.height < 440 ? 88 : 132
                        Accessible.name: qsTr("CPU utilization over the last minute")

                        property var points: panel.history
                        onPointsChanged: requestPaint()
                        onWidthChanged: requestPaint()
                        onHeightChanged: requestPaint()

                        onPaint: {
                            const ctx = getContext("2d")
                            ctx.clearRect(0, 0, width, height)
                            ctx.lineWidth = 1
                            ctx.strokeStyle = panel.theme.borderColor
                            for (const fraction of [0, 0.5, 1]) {
                                const y = 1 + (height - 2) * fraction
                                ctx.beginPath()
                                ctx.moveTo(0, y)
                                ctx.lineTo(width, y)
                                ctx.stroke()
                            }
                            if (!points.length)
                                return

                            const end = points[points.length - 1]
                            const plotWidth = Math.max(0, width - 6)
                            ctx.beginPath()
                            const left = 3 + plotWidth * (1 - (end.time - points[0].time) / 60000)
                            for (let index = 0; index < points.length; ++index) {
                                const point = points[index]
                                const x = 3 + plotWidth * (1 - (end.time - point.time) / 60000)
                                const y = 3 + (height - 6) * (1 - point.usage)
                                if (index === 0)
                                    ctx.moveTo(x, y)
                                else
                                    ctx.lineTo(x, y)
                            }
                            ctx.strokeStyle = panel.theme.accentColor
                            ctx.lineWidth = 2
                            ctx.stroke()
                            if (points.length > 1) {
                                ctx.lineTo(width - 3, height - 1)
                                ctx.lineTo(left, height - 1)
                                ctx.closePath()
                                const fill = ctx.createLinearGradient(0, 0, 0, height)
                                fill.addColorStop(0, Qt.rgba(0.48, 0.82, 0.71, 0.36))
                                fill.addColorStop(1, Qt.rgba(0.48, 0.82, 0.71, 0.02))
                                ctx.fillStyle = fill
                                ctx.fill()
                            }
                            ctx.fillStyle = panel.theme.accentColor
                            ctx.beginPath()
                            ctx.arc(width - 3, 3 + (height - 6) * (1 - end.usage), 2.5, 0, Math.PI * 2)
                            ctx.fill()
                        }
                    }

                    ColumnLayout {
                        Layout.fillHeight: true
                        AxisLabel { text: qsTr("100%") }
                        Item { Layout.fillHeight: true }
                        AxisLabel { text: qsTr("0%") }
                    }
                }

                RowLayout {
                    Layout.fillWidth: true
                    visible: panel.cpuBaseline !== null
                    AxisLabel { text: qsTr("60 seconds ago") }
                    Item { Layout.fillWidth: true }
                    AxisLabel { text: qsTr("Latest") }
                }
            }
        }

        ColumnLayout {
            Layout.fillWidth: true
            spacing: 12

            CapacityRow {
                name: qsTr("Memory")
                capacity: panel.metrics.memory_total
                available: panel.metrics.memory_available
            }

            CapacityRow {
                name: qsTr("Disk")
                capacity: panel.metrics.disk_total
                available: panel.metrics.disk_available
            }

            CapacityRow {
                name: qsTr("Swap")
                capacity: panel.metrics.swap_total
                available: panel.metrics.swap_free
            }
        }

        ColumnLayout {
            Layout.fillWidth: true
            spacing: 0

            MetricRow {
                name: qsTr("Uptime")
                value: Number.isFinite(panel.metrics.uptime_seconds) ? panel.uptime(panel.metrics.uptime_seconds) : ""
            }

            MetricRow {
                name: qsTr("Load average · 1 min")
                value: Number.isFinite(panel.metrics.load_1)
                    ? panel.metrics.load_1.toLocaleString(Qt.locale(), "f", 2) : ""
            }

            MetricRow {
                name: qsTr("Processes in sample")
                value: panel.sample ? (panel.sample.truncated
                    ? qsTr("%1 (partial)").arg(panel.sample.process_count)
                    : String(panel.sample.process_count)) : ""
            }

            MetricRow {
                name: qsTr("Network received")
                value: Number.isFinite(panel.metrics.network_received) ? panel.bytes(panel.metrics.network_received) : ""
            }

            MetricRow {
                name: qsTr("Network sent")
                value: Number.isFinite(panel.metrics.network_sent) ? panel.bytes(panel.metrics.network_sent) : ""
            }
        }
    }

    component AxisLabel: Label {
        color: panel.theme.mutedColor
        font.pointSize: 9
    }

    component CapacityRow: ColumnLayout {
        id: capacityRow

        required property string name
        required property var capacity
        required property var available

        readonly property real used: capacity - available

        Layout.fillWidth: true
        visible: Number.isFinite(capacity) && Number.isFinite(available)
            && capacity > 0 && available >= 0 && available <= capacity
        spacing: 6

        MetricRow {
            name: capacityRow.name
            value: capacityRow.visible ? panel.bytes(capacityRow.used, capacityRow.capacity) : ""
        }

        Rectangle {
            Layout.fillWidth: true
            implicitHeight: 4
            radius: height / 2
            color: panel.theme.borderColor
            Accessible.role: Accessible.ProgressBar
            Accessible.name: capacityRow.visible
                ? qsTr("%1% used").arg(Math.round(100 * capacityRow.used / capacityRow.capacity)) : ""

            Rectangle {
                width: capacityRow.visible ? parent.width * capacityRow.used / capacityRow.capacity : 0
                height: parent.height
                radius: parent.radius
                color: panel.theme.accentColor
            }
        }
    }

    component MetricRow: RowLayout {
        id: metric

        required property string name
        required property string value

        Layout.fillWidth: true
        visible: value.length > 0
        spacing: 12

        Label {
            Layout.fillWidth: true
            Layout.minimumWidth: 0
            topPadding: 6
            bottomPadding: 6
            text: metric.name
            color: panel.theme.mutedColor
            wrapMode: Text.Wrap
        }

        Label {
            Layout.fillWidth: true
            Layout.minimumWidth: 0
            text: metric.value
            color: panel.theme.textColor
            horizontalAlignment: Text.AlignRight
            wrapMode: Text.Wrap
        }
    }
}
