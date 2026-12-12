#pragma once

#include "LauncherUiExport.h"

#include <QDialog>
#include <QMetaObject>
#include <QPointer>

#include <functional>

class QScreen;
class QScrollArea;
class QVBoxLayout;

namespace dockpipe::ui {

class DOCKPIPE_LAUNCHER_UI_EXPORT ContentDialog : public QDialog {
public:
    enum class Lifetime { DeleteOnClose, Reusable };

    explicit ContentDialog(QWidget *owner, const QString &title);

    // The dialog takes ownership of the body and, if present, the action row.
    void setContent(QWidget *body, QWidget *actions, int preferredWidth = 700);
    QWidget *takeBody();
    void setCompactLayout(std::function<void(bool)> relayout);

    // Connect to finished before opening. The default lifetime is for a
    // heap-allocated dialog that deletes itself after dismissal.
    void openFor(QWidget *opener, QWidget *initialFocus = nullptr,
                 Lifetime lifetime = Lifetime::DeleteOnClose);

protected:
    bool event(QEvent *event) override;
    bool eventFilter(QObject *watched, QEvent *event) override;
    void resizeEvent(QResizeEvent *event) override;
    void showEvent(QShowEvent *event) override;

private:
    void bindScreen(QScreen *screen);
    void scheduleFit();
    void fitContent();
    void updateCompactLayout(int width);
    void restoreOpenerFocus();
    int bodyHeightForWidth(int width) const;

    QVBoxLayout *m_layout;
    QScrollArea *m_scroll;
    QWidget *m_body = nullptr;
    QWidget *m_actions = nullptr;
    QPointer<QWidget> m_opener;
    QMetaObject::Connection m_availableGeometryConnection;
    std::function<void(bool)> m_relayout;
    int m_preferredWidth = 700;
    int m_requestedWidth = 0;
    int m_originalBodyMinimumHeight = 0;
    bool m_compact = false;
    bool m_fitQueued = false;
    bool m_fittingGeometry = false;
    bool m_hasShown = false;
};

}
