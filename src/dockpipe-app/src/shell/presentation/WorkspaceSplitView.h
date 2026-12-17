#pragma once

#include <QSplitter>

class QStackedWidget;

class WorkspaceSplitView final : public QSplitter
{
public:
    explicit WorkspaceSplitView(QStackedWidget *pages);

    bool showBeside(QWidget *page);
    void restorePage();
    QWidget *sidePage() const { return m_sidePage; }

private:
    QStackedWidget *m_pages;
    QWidget *m_sidePage = nullptr;
    QWidget *m_placeholder = nullptr;
};
