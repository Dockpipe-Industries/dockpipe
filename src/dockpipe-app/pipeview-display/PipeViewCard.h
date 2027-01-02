#pragma once

#include "Document.h"
#include "Screen.h"
#include <QAbstractButton>
#include <QPainter>
#include <QStyleOptionFocusRect>
#include <QStyle>
#include <QTimer>
#include <QFutureWatcher>
#include <QtConcurrentRun>
#include <functional>

// The display SDK owns the widget lifetime. PipeView supplies the entire visual tree.
class PipeViewCard final : public QAbstractButton {
public:
    using Resolve = std::function<QString()>;

    PipeViewCard(Resolve resolve, std::string command, QWidget* parent)
        : QAbstractButton(parent), locate(std::move(resolve)), action(std::move(command))
    {
        setMinimumSize(220, 110);
        setSizePolicy(QSizePolicy::Expanding, QSizePolicy::Expanding);
        setFocusPolicy(Qt::StrongFocus);
        connect(&timer, &QTimer::timeout, this, [this] {
            if (isVisible() && isEnabled())
                refresh();
        });

        connect(&pending, &QFutureWatcher<Snapshot>::finished, this, [this] {
            present(pending.result());
            refreshing = false;
        });

        timer.start(5000);
        refresh();
    }

    void refresh()
    {
        if (refreshing)
            return;

        refreshing = true;
        pending.setFuture(QtConcurrent::run([resolve = locate, command = action] {
            try {
                const auto project = resolve();
                if (project.isEmpty())
                    return Snapshot{};

                const auto file = project.toStdString();
                return Snapshot{file, native_app::invoke(file, command, "", false).second, false};
            } catch (const std::exception&) {
                return Snapshot{{}, {}, true};
            }
        }));
    }

private:
    struct Snapshot {
        std::string file;
        std::string report;
        bool failed = false;
    };

    void present(const Snapshot& snapshot)
    {
        view.reset();
        QString description = tr("Choose a configured project.");
        if (snapshot.failed)
            description = tr("Unable to read the widget data.");

        if (!snapshot.file.empty()) {
            try {
                auto screen = std::make_unique<Screen>(snapshot.file);
                screen->load(snapshot.report);
                description = QString::fromStdString(screen->summary());
                view = std::move(screen);
            } catch (const std::exception&) {
                description = tr("Unable to read the widget data.");
            }
        }

        setAccessibleName(description.section('\n', 0, 0));
        setAccessibleDescription(description);
        update();
    }

protected:
    void paintEvent(QPaintEvent*) override
    {
        QPainter painter(this);
        if (view) {
            const auto& frame = view->paint(width(), height(), devicePixelRatioF() > 1 ? 2 : 1);
            QImage image(reinterpret_cast<const uchar*>(frame.pixels.data()), frame.width,
                         frame.height, frame.width * 4, QImage::Format_RGB32);

            painter.drawImage(rect(), image);
        } else {
            painter.drawText(rect(), Qt::AlignCenter | Qt::TextWordWrap, accessibleDescription());
        }

        if (hasFocus()) {
            QStyleOptionFocusRect focus;
            focus.initFrom(this);
            focus.rect = rect().adjusted(3, 3, -3, -3);
            style()->drawPrimitive(QStyle::PE_FrameFocusRect, &focus, &painter, this);
        }
    }

private:
    Resolve locate;
    std::string action;
    QTimer timer;
    QFutureWatcher<Snapshot> pending;
    bool refreshing = false;
    std::unique_ptr<Screen> view;
};
