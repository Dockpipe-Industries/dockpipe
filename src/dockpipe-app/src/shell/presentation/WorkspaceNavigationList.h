#pragma once

#include <QListWidget>

class QPushButton;

class WorkspaceNavigationList final : public QListWidget {
public:
    explicit WorkspaceNavigationList(QWidget *parent = nullptr);

    void ensureCurrentItemVisible();
    void updateCompactButton(QPushButton &button, int availableWidth) const;

protected:
    void resizeEvent(QResizeEvent *event) override;
    void showEvent(QShowEvent *event) override;

private:
    bool m_visibilityUpdateQueued = false;
};
