import QtQuick
import QtTest
import ".." as Dockpipe

TestCase {
    name: "MobileTargetPicker"
    when: windowShown
    visible: true
    width: 420
    height: 480

    Dockpipe.DockpipeTargetPicker {
        id: picker
        width: 220
        height: 56
        contextLabel: "Machine"
        model: ["This computer", "Übersetzter Rechnername für eine Umgebung mit mehreren Komponenten"]
        theme: ({
            touchTarget: 48,
            supportingSize: 10,
            accentColor: "#0d6fd1",
            textColor: "#25344a",
            mutedColor: "#53677f",
            borderColor: "#adbbcb",
            selectionColor: "#deebf7",
            surfaceColor: "#ffffff"
        })
    }

    function test_keyboardSelectionAndMirroring() {
        picker.forceActiveFocus()
        verify(picker.activeFocus)
        verify(picker.Accessible.name.indexOf("This computer") !== -1)
        keyClick(Qt.Key_Space)
        tryCompare(picker.popup, "opened", true)
        keyClick(Qt.Key_Down)
        keyClick(Qt.Key_Return)
        tryCompare(picker.popup, "opened", false)
        compare(picker.currentIndex, 1)
        verify(picker.Accessible.name.indexOf(picker.textAt(1)) !== -1)
        verify(picker.activeFocus)
        picker.LayoutMirroring.enabled = true
        compare(picker.leftPadding, 36)
        compare(picker.rightPadding, 12)
        keyClick(Qt.Key_Space)
        tryCompare(picker.popup, "opened", true)
        keyClick(Qt.Key_Escape)
        tryCompare(picker.popup, "opened", false)
        verify(picker.activeFocus)
    }
}
