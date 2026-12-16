#pragma once

#include "DesktopRegistration.h"
#include <QWidget>

class QLabel;
class QPushButton;
class QVBoxLayout;

class DesktopRegistrationWidget final : public QWidget {
    Q_OBJECT

public:
    explicit DesktopRegistrationWidget(QWidget *parent = nullptr);

protected:
    void showEvent(QShowEvent *event) override;

private:
    void refresh();
    void render(const QList<DesktopRegistration> &entries);
    void check(DesktopRegistration selected);
    void repair(DesktopRegistration selected);

    QPushButton *m_refresh;
    QLabel *m_message;
    QVBoxLayout *m_entries;
    bool m_busy = false;
};
