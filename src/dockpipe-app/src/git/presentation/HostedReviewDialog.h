#pragma once

class QJsonArray;
class QWidget;

namespace dockpipe::review {

void openDesktopReview(QWidget *parent, const QJsonArray &repositories);

}
