#pragma once

#include <QString>

struct PairingDestination {
    QString name;
    QString fingerprint;
    bool local = false;
};
