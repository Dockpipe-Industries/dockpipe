#include "HardwareKeyDialog.h"

#include <QApplication>
#include <QComboBox>
#include <QDialogButtonBox>
#include <QJsonArray>
#include <QKeyEvent>
#include <QLabel>
#include <QLineEdit>
#include <QPushButton>
#include <QPlainTextEdit>
#include <QScrollArea>
#include <QScrollBar>

int main(int argc, char **argv)
{
    QApplication application(argc, argv);
    HardwareKeyDialog dialog;
    auto *pin = dialog.findChild<QLineEdit *>("hardwareKeyPin");
    auto *devices = dialog.findChild<QComboBox *>("hardwareKeyDevice");
    auto *confirm = dialog.findChild<QPushButton *>("hardwareKeyConfirm");
    if (!pin || !devices || !confirm || pin->echoMode() != QLineEdit::Password)
        return 1;
    QJsonObject prompt{{"id", QString(32, 'a')}, {"title", "Approve pairing"},
        {"details", "<b>literal fingerprint</b>"}, {"pin_required", true},
        {"devices", QJsonArray{QJsonObject{{"id", "0"}, {"name", "Physical key"}}}}};
    dialog.showPrompt(prompt);
    if (confirm->isEnabled() || !pin->isEnabled() || devices->count() != 1)
        return 2;
    for (auto *label : dialog.findChildren<QLabel *>()) {
        if (label->textFormat() != Qt::PlainText)
            return 3;
    }
    const auto *details = dialog.findChild<QPlainTextEdit *>();
    if (!details || !details->isReadOnly() || details->toPlainText() != "<b>literal fingerprint</b>")
        return 7;
    auto *scroller = dialog.findChild<QScrollArea *>();
    auto *buttons = dialog.findChild<QDialogButtonBox *>();
    if (!scroller || !buttons)
        return 8;

    dialog.show();
    for (int width : {320, 390}) {
        dialog.resize(width, 235);
        QApplication::processEvents();
        const auto *cancel = buttons->button(QDialogButtonBox::Cancel);
        const auto bounds = [&, width](const QWidget *widget) {
            return dialog.rect().contains(QRect(widget->mapTo(&dialog, QPoint()), widget->size()))
                && widget->isVisible() && dialog.width() == width;
        };
        const bool confirmFits = bounds(confirm);
        const bool cancelFits = bounds(cancel);
        const int scrollRange = scroller->verticalScrollBar()->maximum();
        if (dialog.height() != 235 || !confirmFits || !cancelFits || scrollRange <= 0) {
            qWarning("Hardware-key dialog at requested %dx235 is %dx%d: Confirm fits=%d, Cancel fits=%d, scroll range=%d",
                     width, dialog.width(), dialog.height(), confirmFits, cancelFits, scrollRange);
            return 9;
        }

        devices->setFocus(Qt::TabFocusReason);
        scroller->verticalScrollBar()->setValue(0);
        QKeyEvent tab(QEvent::KeyPress, Qt::Key_Tab, Qt::NoModifier);
        QApplication::sendEvent(devices, &tab);
        QApplication::processEvents();
        const auto *viewport = scroller->viewport();
        const QRect pinBounds(pin->mapTo(viewport, QPoint()), pin->size());
        if (!pin->hasFocus() || !viewport->rect().contains(pinBounds)) {
            qWarning("Keyboard navigation did not reveal the PIN field at %d px", width);
            return 10;
        }
    }

    int responses = 0;
    bool correctResponse = false;
    QObject::connect(&dialog, &HardwareKeyDialog::responseReady, &dialog,
                     [&](const QString &id, const QString &device, const QString &value) {
        ++responses;
        correctResponse = id == QString(32, 'a') && device == "0" && value == "private-pin";
    });
    pin->setText("private-pin");
    confirm->click();
    if (!correctResponse || responses != 1 || !pin->text().isEmpty()
        || pin->isEnabled() || devices->isEnabled() || confirm->isEnabled())
        return 4;
    dialog.showStatus("Touch your physical security key.");
    prompt["id"] = QString(32, 'b');
    dialog.showPrompt(prompt);
    if (!pin->text().isEmpty() || !pin->isEnabled() || confirm->isEnabled())
        return 5;
    pin->setText("second-private-pin");
    dialog.reject();
    if (!pin->text().isEmpty() || responses != 1)
        return 6;
    return 0;
}
