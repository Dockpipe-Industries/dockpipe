#include <QString>
#include <QSysInfo>
#include <iostream>

int main()
{
    std::cout << QSysInfo::buildAbi().toStdString();
}
