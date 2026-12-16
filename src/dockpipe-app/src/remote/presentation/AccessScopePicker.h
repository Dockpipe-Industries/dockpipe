#pragma once

#include "DockpipeChoices.h"
#include "InventoryListPresentation.h"
#include "RemoteCommand.h"
#include "RemoteFeatureClient.h"

#include <QComboBox>
#include <QCoreApplication>
#include <QDialog>
#include <QDialogButtonBox>
#include <QHBoxLayout>
#include <QHash>
#include <QJsonArray>
#include <QJsonDocument>
#include <QLabel>
#include <QListWidget>
#include <QPlainTextEdit>
#include <QPushButton>
#include <QSet>
#include <QSignalBlocker>
#include <QVBoxLayout>
#include <utility>

class AccessChoiceCatalog final : public QObject {
public:
    explicit AccessChoiceCatalog(QObject *parent) : QObject(parent), m_command(this)
    {
        reload();
    }

    void reload()
    {
        if (loading())
            return;

        const auto binary = DockpipeChoices::operatorDockpipeBinary();
        if (!binary.isEmpty()) {
            m_command.run(binary, {"remote", "access-choices", "--auth", "never"},
                          [this](bool ok, const QByteArray &output) {
                m_catalogs = ok ? QJsonDocument::fromJson(output).array() : QJsonArray{};
                if (onLoaded)
                    onLoaded();
            });
        }
    }

    std::function<void()> onLoaded;

    bool loading() const { return m_command.busy(); }

    QJsonObject machine(const QString &node, const QString &fingerprint) const
    {
        for (const auto &entry : m_catalogs) {
            const auto catalog = entry.toObject();
            const auto target = catalog.value("target").toObject();
            if (target.value("node").toString() == node && target.value("fingerprint").toString() == fingerprint)
                return catalog;
        }
        return {};
    }

private:
    RemoteCommand m_command;
    QJsonArray m_catalogs;
};

class AccessScopePicker final : public QWidget {
public:
    using Destination = std::function<QPair<QString, QString>()>;

    AccessScopePicker(QString feature, QString scopeKey, const QJsonObject &saved, const AccessChoiceCatalog *catalog,
                      Destination destination, QWidget *parent = nullptr)
        : QWidget(parent), m_feature(std::move(feature)), m_key(std::move(scopeKey)),
          m_selection(saved.value(m_key).toArray()), m_catalog(catalog), m_destination(std::move(destination)),
          m_selectionDestination(m_destination())
    {
        auto *layout = new QHBoxLayout(this);
        layout->setContentsMargins(0, 0, 0, 0);
        m_mode = new QComboBox(this);
        m_mode->setObjectName(QStringLiteral("accessScopeMode"));
        m_mode->addItem(label("Limit access"), "limit");
        m_mode->addItem(label("All"), "all");
        m_mode->setAccessibleName(label("Access scope"));
        const bool legacyAll = m_feature.startsWith("containers.") && !saved.isEmpty() && m_selection.isEmpty();
        m_mode->setCurrentIndex(saved.value("scope").toString() == "all" || legacyAll ? 1 : 0);
        layout->addWidget(m_mode);
        m_mode->setVisible(!selectsStartingFolders());

        m_choose = new QPushButton(this);
        m_choose->setObjectName(QStringLiteral("accessScopeChoose"));
        layout->addWidget(m_choose, 1);
        connect(m_mode, &QComboBox::currentIndexChanged, this, [this] { refresh(); });
        connect(m_choose, &QPushButton::clicked, this, [this] { choose(); });
        refresh();
    }

    void setSelectionChanged(std::function<void()> callback)
    {
        m_selectionChanged = std::move(callback);
    }

    void copyForDestination(const AccessScopePicker &source)
    {
        const QSignalBlocker blocker(m_mode);
        m_mode->setCurrentIndex(source.m_mode->currentIndex());

        if (m_key == QStringLiteral("addresses")) {
            m_selection = source.m_selection;
            m_selectionDestination = m_destination();
        }

        refresh();
    }

    void refreshDestination()
    {
        refresh();
    }

    void selectAllResources()
    {
        if (!selectsStartingFolders())
            m_mode->setCurrentIndex(m_mode->findData(QStringLiteral("all")));
    }

    bool hasPublishedChoices() const
    {
        const auto destination = m_destination();
        return m_catalog && !choices(m_catalog->machine(destination.first, destination.second)).isEmpty();
    }

    bool exceedsLimit() const
    {
        return (selectsStartingFolders() || isLimited()) && m_selection.size() > 32;
    }

    bool isLimited() const
    {
        return m_mode->currentData().toString() == QStringLiteral("limit");
    }

    bool write(QJsonObject &grant, bool otherLimit = false) const
    {
        if (!selectsStartingFolders() && !isLimited()) {
            grant.insert("scope", "all");
            return true;
        }

        if (exceedsLimit())
            return false;

        const bool hasSelection = !m_selection.isEmpty();
        if (hasSelection && m_selectionDestination != m_destination())
            return false;
        if (!hasSelection && (selectsStartingFolders() || !otherLimit))
            return false;
        if (!selectsStartingFolders())
            grant.insert("scope", "limit");
        if (hasSelection)
            grant.insert(m_key, m_selection);
        return true;
    }

private:
    static QString label(const char *message)
    {
        return QCoreApplication::translate("AccessScopePicker", message);
    }

    bool selectsStartingFolders() const
    {
        return m_feature == QStringLiteral("terminal.host");
    }

    void refresh()
    {
        m_choose->setVisible(selectsStartingFolders() || isLimited());
        if (m_selection.isEmpty())
            m_choose->setText(selectsStartingFolders() ? label("Choose starting folders…") : label("Choose…"));
        else if (m_selectionDestination != m_destination())
            m_choose->setText(label("Choose for this computer…"));
        else
            m_choose->setText(label("%1 selected").arg(m_selection.size()));

        if (m_selectionChanged)
            m_selectionChanged();
    }

    QList<QPair<QString, QString>> choices(const QJsonObject &catalog) const
    {
        QList<QPair<QString, QString>> entries;
        if (m_key == "profiles") {
            QHash<QString, QString> titles;
            for (const auto &entry : catalog.value("apps").toArray()) {
                const auto app = entry.toObject();
                titles.insert(app.value("profile").toString(), app.value("title").toString());
            }
            for (const auto &entry : catalog.value("workflow_profiles").toArray()) {
                const auto id = entry.toString();
                entries.append({id, titles.value(id, id)});
            }
        } else if (m_key == "containers") {
            for (const auto &entry : catalog.value("access_containers").toArray()) {
                const auto container = entry.toObject();
                entries.append({container.value("id").toString(), container.value("name").toString()});
            }
        } else if (m_key == "roots") {
            const bool restrictedTerminal = m_feature == QStringLiteral("terminal.restricted");
            auto permission = m_feature;
            if (restrictedTerminal)
                permission = QStringLiteral("restricted_terminal");
            else if (selectsStartingFolders())
                permission = QStringLiteral("terminal");
            else
                permission.replace('.', '_');

            for (const auto &entry : catalog.value("roots").toArray()) {
                const auto root = entry.toObject();
                if (!root.value(permission).toBool())
                    continue;

                auto name = root.value("name").toString();
                if (restrictedTerminal) {
                    const auto mode = root.value("restricted_terminal_write").toBool()
                        ? label("Read and write") : label("Read-only");
                    name = label("%1 · %2").arg(name, mode);
                }
                entries.append({root.value("id").toString(), name});
            }
        }
        return entries;
    }

    static void showChoices(QListWidget &list, const QList<QPair<QString, QString>> &entries, const QJsonArray &selection)
    {
        list.clear();
        QSet<QString> displayed;
        for (const auto &entry : entries) {
            if (entry.first.isEmpty() || displayed.contains(entry.first))
                continue;
            displayed.insert(entry.first);
            auto *item = new QListWidgetItem(entry.second.isEmpty() ? entry.first : entry.second, &list);
            item->setData(Qt::UserRole, entry.first);
            item->setCheckState(selection.contains(entry.first) ? Qt::Checked : Qt::Unchecked);
        }
        for (const auto &entry : selection) {
            if (displayed.contains(entry.toString()))
                continue;
            auto *item = new QListWidgetItem(label("%1 (saved selection)").arg(entry.toString()), &list);
            item->setData(Qt::UserRole, entry.toString());
            item->setCheckState(Qt::Checked);
        }
    }

    void choose()
    {
        const auto currentDestination = m_destination();
        const auto previousSelection = currentDestination == m_selectionDestination ? m_selection : QJsonArray{};
        QDialog dialog(this);
        dialog.setWindowTitle(selectsStartingFolders() ? label("Starting folders") : label("Limit access"));
        auto *layout = new QVBoxLayout(&dialog);
        if (selectsStartingFolders()) {
            auto *notice = new QLabel(label("The shell can access anything the worker account can access. These folders only set where it starts."), &dialog);
            notice->setWordWrap(true);
            layout->addWidget(notice);
        }
        QPlainTextEdit *addresses = nullptr;
        QListWidget *items = nullptr;

        if (m_key == "addresses") {
            auto *help = new QLabel(label("Enter one address per line. Include the port, for example *.example.com:443."), &dialog);
            help->setWordWrap(true);
            layout->addWidget(help);
            QStringList previous;
            for (const auto &item : previousSelection)
                previous.append(item.toString());
            addresses = new QPlainTextEdit(previous.join('\n'), &dialog);
            layout->addWidget(addresses);
        } else {
            items = new QListWidget(&dialog);
            dockpipe::ui::styleInventoryList(*items, dockpipe::ui::InventoryListStyle::Embedded);
            const auto catalog = m_catalog->machine(currentDestination.first, currentDestination.second);
            const auto entries = choices(catalog);
            if (entries.isEmpty()) {
                auto *help = new QLabel(m_catalog->loading() ? label("Access choices are loading. Reopen this picker in a moment.")
                    : label("The selected computer has published no choices for this feature."), &dialog);
                help->setWordWrap(true);
                layout->addWidget(help);
                if (m_key == "containers" && catalog.value("docker_read").toBool()) {
                    help->setText(label("Loading container inventory…"));
                    items->setEnabled(false);
                    const auto intent = RemoteFeatureClient::prepareIntent(catalog.value("target").toObject(), {}, "containers.snapshot", {});
                    RemoteFeatureClient::invoke(&dialog, intent, [items, help, previousSelection](const auto &result) {
                        const auto snapshot = result.value.toObject();
                        if (result.outcome != RemoteFeatureClient::Outcome::Success || !snapshot.value("available").toBool()) {
                            help->setText(label("Container inventory is unavailable on this computer."));
                        } else {
                            QList<QPair<QString, QString>> entries;
                            for (const auto &value : snapshot.value("containers").toArray()) {
                                const auto container = value.toObject();
                                entries.append({container.value("ID").toString(), container.value("Names").toString()});
                            }
                            showChoices(*items, entries, previousSelection);
                            help->setText(label("The selected computer has no containers."));
                            help->setVisible(entries.isEmpty());
                        }
                        items->setEnabled(true);
                    });
                }
            }
            showChoices(*items, entries, previousSelection);
            layout->addWidget(items);
        }

        auto *buttons = new QDialogButtonBox(QDialogButtonBox::Ok | QDialogButtonBox::Cancel, &dialog);
        connect(buttons, &QDialogButtonBox::accepted, &dialog, &QDialog::accept);
        connect(buttons, &QDialogButtonBox::rejected, &dialog, &QDialog::reject);
        layout->addWidget(buttons);
        dialog.resize(420, 320);
        if (dialog.exec() != QDialog::Accepted)
            return;

        m_selection = {};
        m_selectionDestination = currentDestination;
        if (addresses) {
            for (const auto &line : addresses->toPlainText().split('\n')) {
                const auto value = line.trimmed();
                if (!value.isEmpty() && !m_selection.contains(value))
                    m_selection.append(value);
            }
        } else {
            for (int index = 0; index < items->count(); ++index) {
                const auto *item = items->item(index);
                if (item->checkState() == Qt::Checked)
                    m_selection.append(item->data(Qt::UserRole).toString());
            }
        }
        refresh();
    }

    QString m_feature;
    QString m_key;
    QJsonArray m_selection;
    const AccessChoiceCatalog *m_catalog;
    Destination m_destination;
    std::function<void()> m_selectionChanged;
    QPair<QString, QString> m_selectionDestination;
    QComboBox *m_mode = nullptr;
    QPushButton *m_choose = nullptr;
};
