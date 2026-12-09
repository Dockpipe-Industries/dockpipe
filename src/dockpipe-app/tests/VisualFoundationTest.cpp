#include "Theme.h"

#include <QAccessible>
#include <QApplication>
#include <QComboBox>
#include <QDialog>
#include <QDir>
#include <QFile>
#include <QFormLayout>
#include <QFrame>
#include <QHBoxLayout>
#include <QImage>
#include <QLabel>
#include <QLineEdit>
#include <QProgressBar>
#include <QPushButton>
#include <QStyle>
#include <QStyleOptionButton>
#include <QPainter>
#include <QScopeGuard>
#include <QTemporaryDir>
#include <QTest>
#include <QVBoxLayout>

#if QT_VERSION >= QT_VERSION_CHECK(6, 5, 0)
#include <QStyleHints>
#endif

namespace {

QImage renderButton(QPushButton &button)
{
    QStyleOptionButton option;
    option.initFrom(&button);
    option.rect = button.rect();
    option.text = button.text();
    option.state &= ~(QStyle::State_MouseOver | QStyle::State_HasFocus);
    option.state |= QStyle::State_Active | QStyle::State_Raised;
    if (button.isDefault())
        option.features |= QStyleOptionButton::DefaultButton;

    QImage image(button.size(), QImage::Format_ARGB32_Premultiplied);
    image.fill(Qt::transparent);
    QPainter painter(&image);
    button.style()->drawControl(QStyle::CE_PushButton, &option, &painter, &button);
    return image;
}

QColor colorAt(const QWidget &widget, const QPixmap &render, QPoint point)
{
    const qreal scale = render.devicePixelRatio();
    Q_ASSERT(widget.rect().contains(point));
    return render.toImage().pixelColor(qRound(point.x() * scale), qRound(point.y() * scale));
}

void applyTheme(bool dark)
{
    previewDockpipeLauncherTheme(*qApp, dark ? LauncherThemeMode::Dark : LauncherThemeMode::Light);
}

} // namespace

class VisualFoundationTest : public QObject {
    Q_OBJECT

private slots:
    void initTestCase();
    void actionStyleMatchesExistingButtons_data();
    void actionStyleMatchesExistingButtons();
    void referenceControls_data();
    void referenceControls();
    void linuxSchemeProbeDoesNotBlockOrOverrideExplicitTheme();
};

void VisualFoundationTest::initTestCase()
{
    QApplication::setStyle(QStringLiteral("Fusion"));
}

void VisualFoundationTest::linuxSchemeProbeDoesNotBlockOrOverrideExplicitTheme()
{
#ifndef Q_OS_LINUX
    QSKIP("Linux theme preference probe");
#else
#if QT_VERSION >= QT_VERSION_CHECK(6, 5, 0)
    if (QGuiApplication::styleHints()->colorScheme() != Qt::ColorScheme::Unknown)
        QSKIP("The Qt platform already provides a color scheme");
#endif

    QTemporaryDir tools;
    QVERIFY(tools.isValid());
    QFile preference(tools.filePath(QStringLiteral("scheme")));
    const auto selectDesktopScheme = [&preference](const QByteArray &scheme) {
        if (!preference.open(QIODevice::WriteOnly | QIODevice::Truncate))
            return false;
        const auto written = preference.write(scheme);
        preference.close();
        return written == scheme.size();
    };
    QVERIFY(selectDesktopScheme("prefer-dark"));

    QFile executable(tools.filePath(QStringLiteral("gsettings")));
    QVERIFY(executable.open(QIODevice::WriteOnly));
    QVERIFY(executable.write("#!/bin/sh\n/bin/sleep 0.10\n/bin/cat \"${0%/*}/scheme\"\n") > 0);
    executable.close();
    QVERIFY(executable.setPermissions(QFileDevice::ReadOwner | QFileDevice::WriteOwner | QFileDevice::ExeOwner));

    const QByteArray oldPath = qgetenv("PATH");
    const auto restore = qScopeGuard([oldPath] {
        qputenv("PATH", oldPath);
    });
    qputenv("PATH", tools.path().toLocal8Bit());
    previewDockpipeLauncherTheme(*qApp, LauncherThemeMode::Light);
    previewDockpipeLauncherTheme(*qApp, LauncherThemeMode::System);
    QVERIFY(!qApp->property("dockpipeDesktopThemeDark").isValid());
    QTRY_VERIFY(qApp->property("dockpipeDesktopThemeDark").toBool());
    QCOMPARE(qApp->palette().color(QPalette::Window), QColor("#303030"));

    previewDockpipeLauncherTheme(*qApp, LauncherThemeMode::Light);
    QVERIFY(selectDesktopScheme("prefer-light"));
    previewDockpipeLauncherTheme(*qApp, LauncherThemeMode::System);
    QVERIFY(!qApp->property("dockpipeDesktopThemeDark").isValid());
    previewDockpipeLauncherTheme(*qApp, LauncherThemeMode::Dark);
    QTRY_VERIFY(!qApp->property("dockpipeDesktopThemeProbeRunning").toBool());
    QCOMPARE(qApp->palette().color(QPalette::Window), QColor("#303030"));

    previewDockpipeLauncherTheme(*qApp, LauncherThemeMode::System);
    QTRY_VERIFY(qApp->property("dockpipeDesktopThemeDark").isValid());
    QVERIFY(!qApp->property("dockpipeDesktopThemeDark").toBool());
    QCOMPARE(qApp->palette().color(QPalette::Window), QColor("#f3f6fa"));
#endif
}

void VisualFoundationTest::actionStyleMatchesExistingButtons_data()
{
    QTest::addColumn<bool>("defaultAction");
    QTest::newRow("button") << false;
    QTest::newRow("default-dialog-button") << true;
}

void VisualFoundationTest::actionStyleMatchesExistingButtons()
{
    QFETCH(bool, defaultAction);

    for (const auto style : {LauncherActionStyle::Primary, LauncherActionStyle::Secondary}) {
        QDialog legacyDialog;
        QDialog sharedDialog;
        QVBoxLayout legacyLayout(&legacyDialog);
        QVBoxLayout sharedLayout(&sharedDialog);
        auto *legacy = new QPushButton(QStringLiteral("Continue"), &legacyDialog);
        auto *shared = new QPushButton(legacy->text(), &sharedDialog);
        legacyLayout.addWidget(legacy);
        sharedLayout.addWidget(shared);

        legacy->setObjectName(style == LauncherActionStyle::Primary
                                 ? QStringLiteral("primaryButton") : QStringLiteral("secondaryButton"));
        shared->setObjectName(QStringLiteral("reviewContinueAction"));
        setDockpipeActionStyle(*shared, style);
        QCOMPARE(shared->objectName(), QStringLiteral("reviewContinueAction"));

        for (auto *button : {legacy, shared}) {
            button->setAutoDefault(false);
            button->setFocusPolicy(Qt::NoFocus);
            button->setDefault(defaultAction);
            button->setFixedWidth(150);
        }

        legacyDialog.show();
        sharedDialog.show();
        for (const bool dark : {true, false, true}) {
            applyTheme(dark);
            for (const bool enabled : {true, false}) {
                legacy->setEnabled(enabled);
                shared->setEnabled(enabled);

                QCOMPARE(shared->sizeHint(), legacy->sizeHint());
                QCOMPARE(shared->palette().color(QPalette::ButtonText),
                         legacy->palette().color(QPalette::ButtonText));
                QVERIFY2(renderButton(*shared) == renderButton(*legacy),
                         qPrintable(QStringLiteral("%1 %2 action changed in %3 theme.")
                                        .arg(enabled ? "Enabled" : "Disabled",
                                             style == LauncherActionStyle::Primary ? "primary" : "secondary",
                                             dark ? "Dark" : "Light")));
            }
        }
    }
}

void VisualFoundationTest::referenceControls_data()
{
    QTest::addColumn<bool>("dark");
    QTest::addColumn<int>("width");
    QTest::addColumn<int>("pointSize");

    QTest::newRow("light-compact") << false << 320 << 10;
    QTest::newRow("dark-compact") << true << 320 << 10;
    QTest::newRow("light-wide") << false << 640 << 10;
    QTest::newRow("dark-wide") << true << 640 << 10;
    QTest::newRow("light-large-text") << false << 390 << 14;
    QTest::newRow("dark-large-text") << true << 390 << 14;
}

void VisualFoundationTest::referenceControls()
{
    QFETCH(bool, dark);
    QFETCH(int, width);
    QFETCH(int, pointSize);
    applyTheme(dark);

    QDialog dialog;
    dialog.setWindowTitle(QStringLiteral("Review workspace"));
    QFont font = qApp->font();
    font.setPointSize(pointSize);
    dialog.setFont(font);

    auto *layout = new QVBoxLayout(&dialog);
    auto *panel = new QFrame(&dialog);
    panel->setProperty("dockpipeSurface", QStringLiteral("panel"));
    layout->addWidget(panel);
    auto *form = new QFormLayout(panel);
    form->setRowWrapPolicy(QFormLayout::WrapAllRows);
    auto *name = new QLineEdit(QStringLiteral("Atlas workspace"), panel);
    form->addRow(QStringLiteral("&Name"), name);
    auto *selector = new QComboBox(panel);
    selector->addItems({QStringLiteral("This computer"), QStringLiteral("Orchard workstation")});
    form->addRow(QStringLiteral("&Target"), selector);

    auto *hint = new QLabel(QStringLiteral("Review the target before continuing."), panel);
    hint->setWordWrap(true);
    hint->setProperty("dockpipeText", QStringLiteral("hint"));
    form->addRow(hint);

    auto *metric = new QFrame(&dialog);
    metric->setObjectName(QStringLiteral("systemMetricCard"));
    layout->addWidget(metric);
    auto *metricLayout = new QVBoxLayout(metric);
    auto *status = new QLabel(QStringLiteral("Running"), metric);
    status->setObjectName(QStringLiteral("statusBadge"));
    status->setProperty("status", QStringLiteral("running"));
    auto *retry = new QPushButton(QStringLiteral("Retry"), metric);
    retry->setAutoDefault(false);
    setDockpipeActionStyle(*retry, LauncherActionStyle::Primary);
    retry->setEnabled(false);
    auto *metricHeader = new QHBoxLayout;
    metricHeader->addWidget(status);
    metricHeader->addStretch();
    metricHeader->addWidget(retry);
    metricLayout->addLayout(metricHeader);
    auto *progress = new QProgressBar(metric);
    progress->setValue(64);
    progress->setAccessibleName(QStringLiteral("Indexing progress"));
    metricLayout->addWidget(progress);

    auto *actions = new QHBoxLayout;
    auto *cancel = new QPushButton(QStringLiteral("Cancel"), &dialog);
    auto *continueButton = new QPushButton(QStringLiteral("Continue"), &dialog);
    setDockpipeActionStyle(*cancel, LauncherActionStyle::Secondary);
    setDockpipeActionStyle(*continueButton, LauncherActionStyle::Primary);
    cancel->setAutoDefault(false);
    continueButton->setDefault(true);
    actions->addStretch();
    actions->addWidget(cancel);
    actions->addWidget(continueButton);
    layout->addLayout(actions);

    dialog.resize(width, dialog.sizeHint().height());
    dialog.show();
    QTRY_VERIFY_WITH_TIMEOUT(dialog.isActiveWindow(), 1000);
    QCOMPARE(dialog.width(), width);
    for (const QWidget *button : {cancel, continueButton}) {
        const QRect bounds(button->mapTo(&dialog, QPoint()), button->size());
        QVERIFY2(dialog.rect().contains(bounds), "The dialog must keep each action inside its bounds.");
    }

    QCOMPARE(colorAt(dialog, dialog.grab(), QPoint(dialog.width() / 2, 8)),
             QColor(dark ? "#191f29" : "#fafbfd"));
    QCOMPARE(colorAt(*panel, panel->grab(), QPoint(panel->width() / 2, 4)),
             QColor(dark ? "#1b1f26" : "#ffffff"));
    QCOMPARE(hint->palette().color(QPalette::WindowText), QColor(dark ? "#c8c8c8" : "#2d2d2d"));
    QCOMPARE(status->palette().color(QPalette::WindowText), QColor(dark ? "#8ef0b0" : "#0a3d14"));
    QCOMPARE(retry->palette().color(QPalette::Disabled, QPalette::ButtonText),
             QColor(dark ? "#8b96a6" : "#8591a2"));

    name->setFocus(Qt::TabFocusReason);
    QTest::keyClick(name, Qt::Key_Tab);
    QTRY_VERIFY_WITH_TIMEOUT(selector->hasFocus(), 1000);
    const QPoint selectorBorder(selector->width() / 2, 0);
    QCOMPARE(colorAt(*selector, selector->grab(), selectorBorder), QColor(dark ? "#81d4bf" : "#237e69"));
    QCOMPARE(selector->palette().color(QPalette::ButtonText), QColor(dark ? "#d7dde7" : "#1b2230"));
    QCOMPARE(selector->currentText(), QStringLiteral("This computer"));
    auto *accessible = QAccessible::queryAccessibleInterface(selector);
    QVERIFY(accessible);
    QCOMPARE(accessible->role(), QAccessible::ComboBox);

    const QString captureDirectory = qEnvironmentVariable("DOCKPIPE_VISUAL_CAPTURE_DIR");
    if (!captureDirectory.isEmpty()) {
        const QString name = QString::fromLatin1(QTest::currentDataTag()) + QStringLiteral(".png");
        const QString path = QDir(captureDirectory).filePath(name);
        QVERIFY2(dialog.grab().save(path), qPrintable(path));
    }
}

QTEST_MAIN(VisualFoundationTest)
#include "VisualFoundationTest.moc"
