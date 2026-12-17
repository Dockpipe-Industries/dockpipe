#pragma once

#include <QSplitter>

class QStackedWidget;

class WorkspaceSplitView final : public QSplitter
{
public:
    explicit WorkspaceSplitView(QStackedWidget *pages);

    bool showBeside(QWidget *page);
    void restorePage();
    int sidePageIndex() const;
    void setLayoutOrientation(Qt::Orientation direction);
    QWidget *sidePage() const { return m_sidePage; }

private:
    void applySideSize();

    double m_horizontalShare = 0.4;
    double m_verticalShare = 0.4;
    QStackedWidget *m_pages;
    QWidget *m_sidePage = nullptr;
    QWidget *m_placeholder = nullptr;
};
