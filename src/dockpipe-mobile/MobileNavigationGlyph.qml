import QtQuick

Canvas {
    id: icon

    required property string glyph
    required property color ink

    implicitWidth: 20
    implicitHeight: 20
    Accessible.ignored: true

    onInkChanged: requestPaint()
    onGlyphChanged: requestPaint()

    onPaint: {
        const pen = getContext("2d")
        pen.reset()
        pen.clearRect(0, 0, width, height)
        pen.scale(width / 24, height / 24)
        pen.strokeStyle = ink
        pen.lineWidth = 1.55
        pen.lineCap = "round"
        pen.lineJoin = "round"

        function lines(paths) {
            pen.beginPath()
            for (const path of paths) {
                pen.moveTo(path[0], path[1])
                for (let index = 2; index < path.length; index += 2)
                    pen.lineTo(path[index], path[index + 1])
            }
            pen.stroke()
        }

        function ring(x, y, radius) {
            pen.beginPath()
            pen.arc(x, y, radius, 0, 2 * Math.PI)
            pen.stroke()
        }

        switch (glyph) {
        case "filter":
            lines([[4, 6, 20, 6], [7, 12, 17, 12], [10, 18, 14, 18]])
            break
        case "history":
            ring(12, 12, 8)
            lines([[12, 7, 12, 12, 16, 14]])
            break
        case "chevron":
            lines([[9, 5, 16, 12, 9, 19]])
            break
        case "document":
            lines([[6, 3, 14, 3, 19, 8, 19, 21, 6, 21, 6, 3], [14, 3, 14, 8, 19, 8]])
            break
        case "storage":
            pen.beginPath()
            pen.ellipse(4, 3, 16, 6)
            pen.stroke()
            lines([[4, 6, 4, 18], [20, 6, 20, 18]])
            pen.beginPath()
            pen.ellipse(4, 15, 16, 6)
            pen.stroke()
            break
        case "check":
            lines([[5, 12, 10, 17, 19, 7]])
            break
        case "apps":
            for (const x of [4, 14]) {
                for (const y of [4, 14])
                    pen.strokeRect(x, y, 6, 6)
            }
            break
        case "workflows":
            pen.strokeRect(3, 3, 6, 6)
            pen.strokeRect(15, 15, 6, 6)
            lines([[6, 9, 6, 18, 15, 18], [9, 6, 18, 6, 18, 15]])
            break
        case "environments":
            ring(12, 5, 2)
            ring(5, 19, 2)
            ring(19, 19, 2)
            lines([[12, 7, 12, 13, 5, 13, 5, 17], [12, 13, 19, 13, 19, 17]])
            break
        case "containers":
        case "packages":
            lines([[12, 3, 21, 8, 21, 16, 12, 21, 3, 16, 3, 8, 12, 3],
                   [3, 8, 12, 13, 21, 8], [12, 13, 12, 21]])
            break
        case "system":
            lines([[2, 12, 6, 12, 9, 5, 14, 19, 17, 12, 22, 12]])
            break
        case "files":
            lines([[3, 6, 9, 6, 11, 8, 21, 8, 21, 19, 3, 19, 3, 6]])
            break
        case "git":
            ring(7, 5, 2)
            ring(7, 19, 2)
            ring(17, 6, 2)
            lines([[7, 7, 7, 17], [17, 8, 17, 11, 14, 14, 7, 14]])
            break
        case "browser":
            ring(12, 12, 9)
            lines([[3, 12, 21, 12]])
            pen.beginPath()
            pen.ellipse(8, 3, 8, 18)
            pen.stroke()
            break
        case "terminal":
            pen.strokeRect(3, 5, 18, 14)
            lines([[7, 9, 10, 12, 7, 15], [12, 15, 16, 15]])
            break
        case "desktop":
            pen.strokeRect(3, 4, 18, 12)
            lines([[12, 16, 12, 20], [8, 20, 16, 20]])
            break
        case "machine":
            pen.strokeRect(4, 4, 16, 7)
            pen.strokeRect(4, 13, 16, 7)
            lines([[7, 7.5, 8, 7.5], [7, 16.5, 8, 16.5]])
            break
        case "settings":
            lines([[4, 6, 9, 6], [13, 6, 20, 6], [4, 12, 14, 12], [18, 12, 20, 12],
                   [4, 18, 6, 18], [10, 18, 20, 18]])
            ring(11, 6, 2)
            ring(16, 12, 2)
            ring(8, 18, 2)
            break
        }
    }
}
