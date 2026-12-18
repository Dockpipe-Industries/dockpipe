#pragma once

#include "PairingDestination.h"
#include "PairingPermission.h"
#include <QList>

class QScrollArea;

struct PairingMachine {
    PairingDestination target;
    QScrollArea *scroll;
    QList<PairingPermission> permissions;
};
