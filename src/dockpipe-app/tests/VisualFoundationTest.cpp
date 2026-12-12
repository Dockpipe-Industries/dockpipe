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
#include <QRegularExpression>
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
    void stylesheetResources();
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

void VisualFoundationTest::stylesheetResources()
{
    const QRegularExpression comments(QStringLiteral(R"(/\*.*?\*/)"),
                                      QRegularExpression::DotMatchesEverythingOption);
    const QRegularExpression url(QStringLiteral(R"re(url\(\s*['"]?([^'")]+?)['"]?\s*\))re"));

    for (const auto *name : {"dockpipe.qss", "dockpipe-light.qss", "dockpipe-dark.qss"}) {
        QFile file(QStringLiteral(":/theme/") + QString::fromLatin1(name));
        QVERIFY2(file.open(QIODevice::ReadOnly), qPrintable(file.fileName()));
        const QString stylesheet = QString::fromUtf8(file.readAll()).remove(comments);
        QVERIFY2(!stylesheet.trimmed().isEmpty(), name);

        auto resources = url.globalMatch(stylesheet);
        while (resources.hasNext()) {
            const QString resource = resources.next().captured(1);
            QVERIFY2(resource.startsWith(QLatin1String(":/")) && QFile::exists(resource),
                     qPrintable(file.fileName() + QStringLiteral(" references missing Qt resource ") + resource));
        }
    }

    QTest::failOnWarning(QRegularExpression(QStringLiteral("Could not parse .*stylesheet")));
    for (const bool dark : {false, true}) {
        applyTheme(dark);
        QWidget probe;
        probe.ensurePolished();
    }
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
    const QFont previousFont = qApp->font();
    qApp->setStyleSheet(QString());
    QFont scaled = previousFont;
    scaled.setPointSize(pointSize);
    qApp->setFont(scaled);
    applyTheme(dark);
    const auto restoreFont = qScopeGuard([previousFont, dark] {
        qApp->setStyleSheet(QString());
        qApp->setFont(previousFont);
        applyTheme(dark);
    });

    QDialog dialog;
    dialog.setWindowTitle(QStringLiteral("Review workspace"));
    auto *layout = new QVBoxLayout(&dialog);
    auto *form = new QFormLayout;
    form->setContentsMargins(0, 0, 0, 0);
    form->setVerticalSpacing(8);
    layout->addLayout(form);
    form->setRowWrapPolicy(QFormLayout::WrapAllRows);
    auto *name = new QLineEdit(QStringLiteral("Atlas workspace"), &dialog);
    form->addRow(QStringLiteral("Name"), name);
    auto *selector = new QComboBox(&dialog);
    selector->addItems({QStringLiteral("This computer"), QStringLiteral("Orchard workstation")});
    form->addRow(QStringLiteral("Target"), selector);

    auto *hint = new QLabel(QStringLiteral("Setup runs on the selected computer."), &dialog);
    hint->setWordWrap(true);
    hint->setProperty("dockpipeText", QStringLiteral("supporting"));
    form->addRow(hint);

    auto *metric = new QFrame(&dialog);
    metric->setObjectName(QStringLiteral("systemMetricCard"));
    layout->addWidget(metric);
    auto *metricLayout = new QVBoxLayout(metric);
    metricLayout->setContentsMargins(16, 12, 16, 14);
    metricLayout->setSpacing(10);
    auto *progress = new QProgressBar(metric);
    progress->setValue(64);
    progress->setTextVisible(false);
    progress->setAccessibleName(QStringLiteral("Indexing workspace"));

    auto *metricHeader = new QHBoxLayout;
    metricHeader->addWidget(new QLabel(progress->accessibleName(), metric));
    metricHeader->addStretch();
    auto *progressValue = new QLabel(progress->text(), metric);
    progressValue->setAlignment(Qt::AlignTrailing | Qt::AlignVCenter);
    metricHeader->addWidget(progressValue);
    metricLayout->addLayout(metricHeader);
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
    QCOMPARE(hint->palette().color(QPalette::WindowText), QColor(dark ? "#c8c8c8" : "#2d2d2d"));
    QCOMPARE(qApp->font().families().value(0), QStringLiteral("Inter"));
    QCOMPARE(name->font().pointSize(), pointSize);
    QCOMPARE(selector->font().pointSize(), pointSize);
    QCOMPARE(hint->font().pointSize(), pointSize);
    QCOMPARE(progressValue->font().pointSize(), pointSize);
    QCOMPARE(progress->height(), 6);
    QVERIFY(!progress->isTextVisible());
    QCOMPARE(progressValue->text(), progress->text());
    QVERIFY(progressValue->geometry().bottom() < progress->geometry().top());
    const QImage renderedProgress = progress->grab().toImage();
    const int center = renderedProgress.height() / 2;
    QCOMPARE(renderedProgress.pixelColor(renderedProgress.width() / 4, center),
             QColor(dark ? "#75b5ec" : "#307bbd"));
    QCOMPARE(renderedProgress.pixelColor(renderedProgress.width() * 3 / 4, center),
             QColor(dark ? "#303a48" : "#e2e9f2"));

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
