import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import QtQuick.Controls.Basic as Basic

Item {
    id: page

    required property var theme
    required property string section
    required property bool active
    required property bool signedIn

    property var workspaceContext: null
    property int machineIndex: -1
    property int rootIndex: -1
    property var machines: []
    property var rows: []
    property string message
    property string resultSummary
    property string gitBranch
    property bool gitHasHead
    property string gitNotice
    property var diffChange: null
    property var diffCommit: null
    property string diffComparison
    property string gitIndexError
    readonly property string diffPath: diffChange ? diffChange.path : ""
    readonly property string diffTitle: diffCommit ? diffCommit.id.slice(0, 8) : diffPath.split("/").pop()
    property string gitMode: "changes"
    property var historyCommits: []
    property string historyBranch
    property string historyHead
    property string historyError
    property bool historyHasMore: false
    property bool historyReloadPending: false
    property string folderPath
    property bool filteringFiles: false
    property string fileFilter
    property string filePath
    property string savedFileText
    property string submittedFileText
    property string fileRevision
    property bool fileSaved: false
    property bool fileBOM: false
    property bool fileCRLF: false
    property bool fileMixedEOL: false
    property bool fileRepresentable: false
    property int contextGeneration: 0
    property var afterDiscard: null
    property string fileError
    property bool fileRevisionConflict: false
    property var reviewedFile: null
    property string conflictReadError
    property bool fileRequestPending: false
    property string nextAfter
    property string revision
    property bool requestingNextPage: false
    property bool needsCatalog: false
    property bool discovering: false
    property bool initialized: false

    readonly property var selectedMachine: machines[machineIndex] || null
    readonly property var roots: selectedMachine ? selectedMachine.roots || [] : []
    readonly property var selectedRoot: roots[rootIndex] || null
    readonly property bool usesRoot: section === "files" || section === "git" || section === "terminal"
    readonly property bool canLoad: selectedMachine !== null && (!usesRoot || selectedRoot !== null)
    readonly property bool terminalLocked: terminalPane.locked
    readonly property bool canSwitchWorkspace: active && usesRoot && !transport.busy && !terminalPane.locked
    readonly property bool canRefresh: active && !transport.busy && !terminalPane.locked && !readingFile
    readonly property string workspaceName: workspaceContext && workspaceContext.rootName
        ? workspaceContext.rootName : qsTr("Choose workspace")
    readonly property string workspaceMachine: workspaceContext ? workspaceContext.node : ""
    readonly property bool readingFile: filePath.length > 0
    readonly property bool readingDiff: diffPath.length > 0 || diffCommit !== null
    readonly property bool splitEditor: readingFile && width >= 780
    readonly property string fileName: filePath.split("/").pop() || ""
    readonly property bool canEditFile: readingFile && fileRevision.length > 0 && !fileMixedEOL && fileRepresentable
        && selectedRoot !== null && selectedRoot.files_write
    readonly property bool fileDirty: canEditFile && codeDocument.sourceText !== savedFileText
    readonly property bool savingFile: fileSaver.busy
    readonly property bool canSaveFile: fileDirty && !savingFile && !fileRevisionConflict
    readonly property bool savingGit: gitWriter.busy
    readonly property bool canFilterFiles: section === "files" && canLoad && !readingFile
    readonly property var visibleRows: {
        const query = fileFilter.trim().toLowerCase()
        if (section !== "files" || !filteringFiles || query.length === 0)
            return rows

        return rows.filter(row => row.title.toLowerCase().includes(query))
    }

    function sectionTitle() {
        switch (section) {
        case "files": return qsTr("Files")
        case "git": return qsTr("Git")
        case "containers": return qsTr("Containers")
        case "terminal": return qsTr("Terminal")
        case "system": return qsTr("System")
        default: return ""
        }
    }

    function updateCatalog() {
        if (!initialized)
            return

        ++contextGeneration
        afterDiscard = null
        discardChanges.close()
        hostedReviewDialog.close()
        systemMetrics.reset()
        resetGitHistory()
        machineIndex = -1
        rootIndex = -1
        machines = []
        folderPath = ""
        filteringFiles = false
        fileFilter = ""
        closeFile()
        rows = []
        message = ""
        resultSummary = ""
        gitBranch = ""
        gitHasHead = false
        gitNotice = ""
        resetGitDiff()
        nextAfter = ""
        revision = ""
        requestingNextPage = false
        needsCatalog = active
        transport.reset()
        loadPendingCatalog()
    }

    function loadPendingCatalog() {
        if (!needsCatalog || transport.busy)
            return

        needsCatalog = false
        discovering = true
        transport.request({ view: section, catalog: true })
    }

    function load(path, after, expectedRevision) {
        if (!active || !canLoad || transport.busy)
            return

        discovering = false
        requestingNextPage = section === "files" && Boolean(after)
        if (!requestingNextPage) {
            resultSummary = ""
            rows = []
            nextAfter = ""
            revision = ""
        }
        message = ""
        transport.request({
            view: section,
            target: selectedMachine.target,
            root: selectedRoot ? selectedRoot.id : "",
            path: path,
            after: after,
            revision: expectedRevision
        })
    }

    function openFile(path) {
        clearFileConflict()
        filePath = path
        savedFileText = ""
        fileRevision = ""
        fileEditor.text = ""
        fileError = ""
        fileView.contentItem.contentY = 0
        fileRequestPending = true
        fileReader.reset()
        readerPage.forceActiveFocus()
    }

    function requestFile() {
        if (!fileRequestPending || fileReader.busy || !active || !canLoad)
            return

        fileRequestPending = false
        fileReader.request({
            view: "file-content",
            target: selectedMachine.target,
            root: selectedRoot.id,
            path: filePath
        })
    }

    function closeFile() {
        clearFileConflict()
        fileRequestPending = false
        filePath = ""
        fileSaved = false
        fileRevision = ""
        savedFileText = ""
        submittedFileText = ""
        fileEditor.text = ""
        fileError = ""
        fileReader.reset()
        fileSaver.reset()
    }

    function leaveFile(afterClose) {
        if (savingFile)
            return

        if (fileDirty) {
            const generation = contextGeneration
            afterDiscard = () => {
                if (!active || !signedIn || contextGeneration !== generation)
                    return

                closeFile()
                if (afterClose)
                    afterClose()
            }
            discardChanges.open()
            return
        }

        closeFile()
        if (afterClose)
            afterClose()
    }

    function reviewFileConflict() {
        if (!fileRevisionConflict || fileConflictReader.busy || !active || !canLoad)
            return

        reviewedFile = null
        conflictReadError = ""
        fileConflictReview.showDraft = false
        fileConflictReview.open()
        fileConflictReader.request({
            view: "file-content",
            target: selectedMachine.target,
            root: selectedRoot.id,
            path: filePath
        })
    }

    function clearFileConflict() {
        fileRevisionConflict = false
        reviewedFile = null
        conflictReadError = ""
        fileConflictReader.reset()
        fileConflictReview.close()
    }

    function useReviewedRevision() {
        if (!fileRevisionConflict || !reviewedFile || !reviewedFile.revision || reviewedFile.mixed_eol)
            return

        savedFileText = normalizedFileText(reviewedFile)
        fileBOM = Boolean(reviewedFile.bom)
        fileCRLF = Boolean(reviewedFile.crlf)
        fileRevision = reviewedFile.revision
        fileSaved = !fileDirty
        fileError = ""
        clearFileConflict()
    }

    function normalizedFileText(result) {
        return (result.text || "").replace(/\r\n?/g, "\n")
    }

    function saveFile() {
        if (!canSaveFile)
            return

        fileError = ""
        submittedFileText = codeDocument.sourceText
        fileSaver.request({
            view: "file-save",
            target: selectedMachine.target,
            root: selectedRoot.id,
            path: filePath,
            revision: fileRevision,
            text: submittedFileText,
            bom: fileBOM,
            crlf: fileCRLF
        })
    }

    function chooseWorkspace(machinePosition, rootPosition) {
        if (!canSwitchWorkspace)
            return

        workspacePicker.close()
        if (machineIndex === machinePosition && rootIndex === rootPosition)
            return

        const switchWorkspace = () => {
            machineIndex = machinePosition
            rootIndex = rootPosition
            selectRoot()
        }
        if (readingFile)
            leaveFile(switchWorkspace)
        else
            switchWorkspace()
    }

    function refresh() {
        if (!canRefresh)
            return

        if (section === "git" && gitMode === "history" && canLoad)
            loadGitHistory(true)
        else if (!canLoad || section === "terminal")
            updateCatalog()
        else
            load(folderPath, "", "")
    }

    function openGitDiff(change, comparison) {
        if (!change || gitReader.busy || savingGit || revision.length === 0 || !canLoad)
            return

        diffChange = change
        diffCommit = null
        diffComparison = comparison
        gitReader.request({ view: "git-diff", target: selectedMachine.target, root: selectedRoot.id,
                            path: change.path, revision: revision, comparison: comparison })
        diffView.forceActiveFocus()
    }

    function setGitMode(mode) {
        if (gitMode === mode)
            return

        gitMode = mode
        if (mode === "history")
            loadGitHistory(true)
        else
            refresh()
    }

    function resetGitHistory() {
        historyReloadPending = false
        gitHistoryReader.reset()
        historyCommits = []
        historyBranch = ""
        historyError = ""
        historyHead = ""
        historyHasMore = false
    }

    function loadGitHistory(reload) {
        if (!active || !canLoad || (!reload && !historyHasMore))
            return
        if (gitHistoryReader.busy) {
            if (reload)
                historyReloadPending = true
            return
        }

        historyReloadPending = false
        historyError = ""
        gitHistoryReader.request({ view: "git-history", target: selectedMachine.target, root: selectedRoot.id,
                                   offset: reload ? 0 : historyCommits.length, revision: reload ? "" : historyHead })
    }

    function openGitCommit(commit) {
        if (!commit || !canLoad || gitReader.busy || savingGit)
            return

        diffChange = null
        diffCommit = commit
        diffComparison = ""
        gitReader.request({ view: "git-commit", target: selectedMachine.target, root: selectedRoot.id, path: commit.id })
        diffView.forceActiveFocus()
    }

    function closeGitDiff() {
        if (savingGit)
            return

        resetGitDiff()
    }

    function resetGitDiff() {
        diffChange = null
        diffCommit = null
        diffComparison = ""
        gitIndexError = ""
        gitReader.reset()
        gitWriter.reset()
    }

    function updateGitIndex(action) {
        if (!readingDiff || !selectedRoot || !selectedRoot.git_write || !canLoad
            || revision.length === 0 || gitReader.busy || savingGit || gitIndexError.length > 0)
            return

        gitWriter.request({ view: "git-index", target: selectedMachine.target, root: selectedRoot.id,
                           path: diffPath, revision: revision, action: action })
    }

    function applyGitStatus(result) {
        gitBranch = result.branch || ""
        gitHasHead = Boolean(result.has_head)
        gitNotice = result.notice || ""
    }

    function toggleFileFilter() {
        filteringFiles = !filteringFiles
        if (filteringFiles)
            filterEditor.forceActiveFocus()
        else
            fileFilter = ""
    }

    function openWorkspacePicker() {
        if (canSwitchWorkspace)
            workspacePicker.open()
    }

    function workspaceChoices(query) {
        const search = query.trim().toLowerCase()
        const choices = []
        for (let machinePosition = 0; machinePosition < machines.length; machinePosition++) {
            const machine = machines[machinePosition]
            const machineRoots = machine.roots || []
            const node = machine.target.node
            for (let rootPosition = 0; rootPosition < machineRoots.length; rootPosition++) {
                const root = machineRoots[rootPosition]
                if (!node.toLowerCase().includes(search) && !root.name.toLowerCase().includes(search))
                    continue

                choices.push({
                    node: node,
                    name: root.name,
                    machinePosition: machinePosition,
                    rootPosition: rootPosition
                })
            }
        }
        return choices
    }

    function selectRoot() {
        systemMetrics.reset()
        resetGitHistory()

        if (usesRoot && selectedMachine) {
            const target = selectedMachine.target
            workspaceContext = {
                node: target.node,
                fingerprint: target.fingerprint,
                rootId: selectedRoot ? selectedRoot.id : "",
                rootName: selectedRoot ? selectedRoot.name : ""
            }
        }

        folderPath = ""
        fileFilter = ""
        closeFile()
        rows = []
        nextAfter = ""
        revision = ""
        message = ""
        resultSummary = ""
        if (canLoad && section !== "terminal")
            load("", "", "")
        if (canLoad && section === "git" && gitMode === "history")
            loadGitHistory(true)
    }

    function restoreWorkspaceContext() {
        const previous = usesRoot ? workspaceContext : null
        machineIndex = previous
            ? machines.findIndex(entry => entry.target.node === previous.node
                                 && entry.target.fingerprint === previous.fingerprint)
            : machines.length === 1 ? 0 : -1

        if (previous && !selectedMachine) {
            message = qsTr("%1 is unavailable in %2. Choose another machine or return to a view that supports it.")
                .arg(previous.node).arg(sectionTitle())
            return
        }

        if (previous && previous.rootId) {
            rootIndex = roots.findIndex(root => root.id === previous.rootId)
            if (!selectedRoot) {
                message = qsTr("%1 is unavailable in %2. Choose another workspace or return to a view that supports it.")
                    .arg(previous.rootName).arg(sectionTitle())
                return
            }
        } else {
            rootIndex = roots.length === 1 ? 0 : -1
        }

        if (selectedMachine)
            selectRoot()
    }

    function goUp() {
        const separator = folderPath.lastIndexOf("/")
        folderPath = separator >= 0 ? folderPath.slice(0, separator) : ""
        fileFilter = ""
        load(folderPath, "", "")
    }

    Connections {
        target: page.theme
        function onMachineContextChanged() {
            const preferred = page.theme.machineContext
            if (preferred && page.workspaceContext
                && !page.theme.matchesMachine(page.workspaceContext, preferred))
                page.workspaceContext = null
            if (page.active)
                page.updateCatalog()
        }
    }

    onSectionChanged: {
        workspacePicker.close()
        updateCatalog()
    }
    onActiveChanged: {
        if (!active && initialized) {
            workspacePicker.close()
            discardChanges.close()
        }
        updateCatalog()
    }
    onSignedInChanged: {
        if (!signedIn) {
            hostedReviewReader.dismissHostedReviewPresentation()
            afterDiscard = null
            discardChanges.close()
            workspaceContext = null
            resetGitDiff()
        }
    }
    Component.onCompleted: {
        initialized = true
        updateCatalog()
    }

    ResourceViewClient {
        id: fileReader

        onChanged: page.requestFile()
        onCompleted: {
            if (!page.readingFile)
                return

            const result = fileReader.result
            page.fileError = result.message || ""
            if (page.fileError.length > 0)
                return

            page.savedFileText = page.normalizedFileText(result)
            fileEditor.text = page.savedFileText
            page.fileRepresentable = codeDocument.sourceText === page.savedFileText
            page.fileBOM = Boolean(result.bom)
            page.fileCRLF = Boolean(result.crlf)
            page.fileMixedEOL = Boolean(result.mixed_eol)
            page.fileRevision = result.revision || ""
        }
    }

    ResourceViewClient {
        id: fileConflictReader

        onCompleted: {
            if (!page.readingFile || !page.fileRevisionConflict)
                return

            if (result.revision)
                page.reviewedFile = result
            else
                page.conflictReadError = result.message || qsTr("Could not read the current file.")
        }
    }

    ResourceViewClient {
        id: fileSaver

        onCompleted: {
            if (!page.readingFile)
                return

            const result = fileSaver.result
            const submitted = page.submittedFileText
            page.submittedFileText = ""
            page.fileError = result.message || ""
            page.fileRevisionConflict = Boolean(result.file_revision_conflict)
            if (page.fileError.length > 0)
                return

            page.savedFileText = submitted
            page.fileSaved = !page.fileDirty
            page.fileRevision = result.revision || ""
        }
    }

    ResourceViewClient { id: hostedReviewCancellation }

    ResourceViewClient {
        id: hostedReviewReader
        onCompleted: {
            if (!hostedReviewDialog.acceptingReplies)
                return

            if (result.provider_reconnect) {
                hostedReviewDialog.authorizationCode = ""
                hostedReviewDialog.connected = false
                hostedReviewDialog.message = qsTr("Reconnect GitHub to open this review.")
            } else if (result.message) {
                hostedReviewDialog.authorizationCode = ""
                hostedReviewDialog.message = result.message
            } else if (result.provider_code) {
                hostedReviewDialog.authorizationCode = result.provider_code
                hostedReviewDialog.request({ view: "git-github-complete", target: hostedReviewDialog.target, root: hostedReviewDialog.root })
            } else if (hostedReviewDialog.operation === "git-github-complete" && result.provider_connected) {
                hostedReviewDialog.authorizationCode = ""
                hostedReviewDialog.connected = true
                hostedReviewDialog.message = qsTr("GitHub connected.")
            } else if (result.hosted_review) {
                if (hostedReviewReader.presentHostedReview())
                    hostedReviewDialog.close()
                else
                    hostedReviewDialog.message = qsTr("The review viewer could not open.")
            } else {
                hostedReviewDialog.connected = Boolean(result.provider_connected)
                hostedReviewDialog.repositories = (result.hosted_repositories || []).filter(entry => entry.provider === "github")
                if (hostedReviewDialog.repositories.length === 0)
                    hostedReviewDialog.message = qsTr("This workspace did not report a supported GitHub remote.")
            }
        }
    }

    Dialog {
        id: hostedReviewDialog
        anchors.centerIn: Overlay.overlay
        width: Math.min(page.width - 24, 440)
        modal: true
        title: qsTr("Open pull request")

        property var repositories: []
        property var target
        property string root
        property string message
        property string authorizationCode
        property bool connected: false

        property string operation
        function request(intent) {
            operation = intent.view
            hostedReviewReader.request(intent)
        }

        property bool acceptingReplies: false
        onAboutToShow: acceptingReplies = true
        onAboutToHide: {
            acceptingReplies = false
            hostedReviewReader.reset()
            hostedReviewCancellation.request({ view: "git-github-cancel", target: hostedReviewDialog.target, root: hostedReviewDialog.root })
            authorizationCode = ""
        }

        contentItem: ColumnLayout {
            spacing: 10

            DockpipeTargetPicker {
                id: reviewRepository
                Layout.fillWidth: true
                theme: page.theme
                contextLabel: qsTr("Repository")
                model: hostedReviewDialog.repositories.map(entry => entry.web_url.substring("https://github.com/".length))
                enabled: !hostedReviewReader.busy && count > 0
            }

            TextField {
                id: reviewNumber
                Layout.fillWidth: true
                Layout.minimumHeight: page.theme.touchTarget
                inputMethodHints: Qt.ImhDigitsOnly
                maximumLength: 10
                validator: RegularExpressionValidator { regularExpression: /[0-9]{1,10}/ }
                readonly property int number: acceptableInput && Number(text) <= 2147483647 ? Number(text) : 0
                placeholderText: qsTr("Pull request number")
                Accessible.name: placeholderText
            }

            TextField {
                id: githubClientID
                Layout.fillWidth: true
                visible: !hostedReviewDialog.connected && !hostedReviewDialog.authorizationCode
                enabled: !hostedReviewReader.busy
                placeholderText: qsTr("GitHub App client ID")
                Accessible.name: placeholderText
                maximumLength: 80
            }

            DockpipeActionButton {
                Layout.fillWidth: true
                visible: githubClientID.visible
                theme: page.theme
                text: qsTr("Connect GitHub")
                enabled: githubClientID.text.trim().length >= 8 && !hostedReviewReader.busy
                onClicked: {
                    hostedReviewDialog.message = ""
                    hostedReviewDialog.request({ view: "git-github-start", target: hostedReviewDialog.target,
                        root: hostedReviewDialog.root, provider_client_id: githubClientID.text.trim() })
                }
            }

            Label {
                Layout.fillWidth: true
                visible: text.length > 0
                wrapMode: Text.WordWrap
                textFormat: Text.PlainText
                text: hostedReviewDialog.message
                    || (hostedReviewDialog.authorizationCode ? qsTr("Enter this code on GitHub.")
                        : hostedReviewReader.busy ? qsTr("Loading…") : "")
            }

            TextField {
                Layout.fillWidth: true
                visible: hostedReviewDialog.authorizationCode.length > 0
                readOnly: true
                selectByMouse: true
                text: hostedReviewDialog.authorizationCode
                Accessible.name: qsTr("GitHub verification code")
            }

            DockpipeActionButton {
                Layout.fillWidth: true
                visible: hostedReviewDialog.authorizationCode.length > 0
                theme: page.theme
                text: qsTr("Open GitHub")
                onClicked: {
                    if (!hostedReviewReader.openHostedReviewVerification())
                        hostedReviewDialog.message = qsTr("Could not open GitHub verification. Try again.")
                }
            }

            RowLayout {
                Layout.fillWidth: true

                DockpipeActionButton {
                    Layout.fillWidth: true
                    theme: page.theme
                    text: qsTr("Cancel")
                    onClicked: hostedReviewDialog.close()
                }

                DockpipeActionButton {
                    Layout.fillWidth: true
                    theme: page.theme
                    text: qsTr("Open pull request")
                    enabled: reviewRepository.currentIndex >= 0 && reviewNumber.number > 0
                        && !hostedReviewReader.busy
                    onClicked: {
                        const repository = hostedReviewDialog.repositories[reviewRepository.currentIndex]
                        if (!repository)
                            return
                        hostedReviewDialog.message = ""
                        hostedReviewDialog.request({ view: "git-hosted-review", target: hostedReviewDialog.target,
                            root: hostedReviewDialog.root, path: repository.web_url, review_number: reviewNumber.number })
                    }
                }
            }
        }
    }

    Dialog {
        id: fileConflictReview

        property bool showDraft: false

        parent: Overlay.overlay
        anchors.centerIn: parent
        width: Math.min(parent.width - 2 * page.theme.gutter, 640)
        title: qsTr("Review the current file")
        modal: true
        standardButtons: Dialog.Cancel

        ColumnLayout {
            width: parent.width
            spacing: page.theme.pageSpacing

            Label {
                Layout.fillWidth: true
                wrapMode: Text.Wrap
                text: {
                    if (fileConflictReader.busy || !page.reviewedFile)
                        return page.conflictReadError || qsTr("Reading the current file…")
                    if (page.reviewedFile.mixed_eol)
                        return qsTr("The current file has mixed line endings. Your draft is still available.")
                    return qsTr("Compare the current file with your draft before choosing a revision. Your draft stays in the editor.")
                }
            }

            ViewButton {
                visible: page.reviewedFile !== null
                text: fileConflictReview.showDraft ? qsTr("Show current file") : qsTr("Show my draft")
                onClicked: fileConflictReview.showDraft = !fileConflictReview.showDraft
            }

            ScrollView {
                Layout.fillWidth: true
                Layout.preferredHeight: Math.min(280, fileConflictReview.parent.height / 3)
                visible: page.reviewedFile !== null
                contentWidth: availableWidth
                clip: true

                Basic.TextArea {
                    readOnly: true
                    selectByMouse: true
                    textFormat: TextEdit.PlainText
                    wrapMode: TextEdit.Wrap
                    font: codeDocument.editorFont
                    Accessible.name: fileConflictReview.showDraft ? qsTr("My draft") : qsTr("Current file")
                    text: fileConflictReview.showDraft ? codeDocument.sourceText
                        : page.reviewedFile ? page.normalizedFileText(page.reviewedFile) : ""
                }
            }

            ViewButton {
                visible: page.reviewedFile !== null && !page.reviewedFile.mixed_eol
                text: qsTr("Use this revision")
                onClicked: page.useReviewedRevision()
            }
        }
    }

    Dialog {
        id: discardChanges

        parent: Overlay.overlay
        anchors.centerIn: parent
        width: Math.min(parent.width - 2 * page.theme.gutter, 380)
        title: qsTr("Discard unsaved changes?")
        modal: true
        standardButtons: Dialog.Discard | Dialog.Cancel
        onDiscarded: {
            const next = page.afterDiscard
            page.afterDiscard = null
            close()
            if (next)
                next()
        }
        onClosed: page.afterDiscard = null

        Label {
            width: parent.width
            text: qsTr("Your edits to %1 will be lost.").arg(page.fileName)
            textFormat: Text.PlainText
            wrapMode: Text.Wrap
        }
    }

    ResourceViewClient {
        id: gitReader
    }

    ResourceViewClient {
        id: gitHistoryReader
        onChanged: {
            if (!busy && page.historyReloadPending)
                Qt.callLater(() => {
                    if (page.historyReloadPending && page.active && page.section === "git" && page.gitMode === "history")
                        page.loadGitHistory(true)
                })
        }
        onCompleted: {
            const history = result.git_history
            if (!history) {
                page.historyError = result.message || qsTr("Could not read commit history.")
                if (result.history_changed) {
                    page.historyHasMore = false
                    page.historyError = qsTr("The branch changed. Refresh to load the latest commit history.")
                }
                return
            }

            page.historyCommits = history.offset === 0 ? history.commits : page.historyCommits.concat(history.commits)
            page.historyBranch = result.branch || ""
            page.historyHead = result.revision || ""
            page.historyHasMore = history.has_more
        }
    }

    ResourceViewClient {
        id: gitWriter
        onCompleted: {
            if (!page.active || page.section !== "git")
                return

            const updatedStatus = result
            if (updatedStatus.message) {
                page.gitIndexError = updatedStatus.message
                return
            }

            page.closeGitDiff()
            page.rows = updatedStatus.rows || []
            page.revision = updatedStatus.revision || ""
            page.applyGitStatus(updatedStatus)
        }
    }

    Timer {
        interval: 5000
        repeat: true
        running: page.active && page.section === "system" && page.canLoad
                 && Qt.application.state === Qt.ApplicationActive
        onTriggered: page.refresh()
    }

    ResourceViewClient {
        id: transport

        onChanged: page.loadPendingCatalog()
        onCompleted: {
            if (!page.active)
                return

            const result = transport.result
            const wasNextPage = page.requestingNextPage
            page.requestingNextPage = false
            page.message = result.message || ""
            if (page.discovering) {
                page.machines = (result.targets || []).filter(entry =>
                    page.theme.matchesMachine(entry.target, page.theme.machineContext))
                if (page.message.length === 0) {
                    page.restoreWorkspaceContext()
                    if (page.machines.length === 0 && page.message.length === 0)
                        page.message = qsTr("No available machines grant access to this view.")
                    else if (result.notice)
                        page.message = result.notice
                }
            } else {
                if (wasNextPage && page.message.length > 0) {
                    if (result.folder_changed) {
                        page.nextAfter = ""
                        page.revision = ""
                        page.message = qsTr("This folder changed. Refresh before loading another page.")
                    }
                    return
                }
                if (page.section === "system")
                    systemMetrics.record(result.system || null)
                page.rows = result.rows || []
                page.resultSummary = result.text || ""
                if (page.section === "git")
                    page.applyGitStatus(result)
                page.nextAfter = result.after || ""
                page.revision = result.revision || ""
            }
        }
    }

    Popup {
        id: workspacePicker

        objectName: "workspacePicker"
        parent: page
        modal: true
        focus: true
        padding: page.theme.gutter
        width: Math.max(0, Math.min(480, page.width - 2 * page.theme.gutter))
        height: Math.max(0, Math.min(page.height - 2 * page.theme.gutter,
                         pickerHeading.implicitHeight + (searchWorkspace.visible ? searchWorkspace.implicitHeight : 0)
                         + Math.max(56, choices.count * 56) + 2 * padding + 16))
        x: (page.width - width) / 2
        y: page.theme.wideNavigation ? (page.height - height) / 2 : page.height - height - page.theme.gutter
        onClosed: searchWorkspace.clear()

        Overlay.modal: Rectangle {
            color: "#88000000"
        }

        background: Rectangle {
            radius: 16
            color: page.theme.surfaceColor
            border.color: page.theme.borderColor
        }

        contentItem: ColumnLayout {
            spacing: 8

            RowLayout {
                id: pickerHeading

                Layout.fillWidth: true

                Label {
                    Layout.fillWidth: true
                    Layout.minimumWidth: 0
                    text: qsTr("Switch workspace")
                    font.weight: Font.DemiBold
                    font.pointSize: 16
                    elide: Text.ElideRight
                    color: page.theme.textColor
                    Accessible.role: Accessible.Heading
                }

                ToolButton {
                    Layout.minimumWidth: page.theme.touchTarget
                    Layout.minimumHeight: page.theme.touchTarget
                    text: "×"
                    Accessible.name: qsTr("Close workspace picker")
                    onClicked: workspacePicker.close()
                }
            }

            TextField {
                id: searchWorkspace

                objectName: "searchWorkspace"
                visible: choices.model.length > 5 || text.length > 0
                Layout.fillWidth: true
                Layout.minimumHeight: page.theme.touchTarget
                placeholderText: qsTr("Find a workspace or machine")
                Accessible.name: placeholderText
            }

            Label {
                Layout.fillWidth: true
                visible: choices.count === 0
                text: searchWorkspace.text.length > 0 ? qsTr("No matching workspaces.")
                    : qsTr("No workspaces are available in %1.").arg(page.sectionTitle())
                wrapMode: Text.Wrap
                color: page.theme.mutedColor
            }

            ListView {
                id: choices

                Layout.fillWidth: true
                Layout.fillHeight: true
                clip: true
                model: workspacePicker.visible ? page.workspaceChoices(searchWorkspace.text) : []
                ScrollBar.vertical: ScrollBar {}

                delegate: ItemDelegate {
                    id: choice

                    required property var modelData
                    readonly property bool selected: modelData.machinePosition === page.machineIndex
                        && modelData.rootPosition === page.rootIndex
                    objectName: "workspace-choice-" + modelData.machinePosition + "-" + modelData.rootPosition
                    width: choices.width
                    implicitHeight: Math.max(56, implicitContentHeight + topPadding + bottomPadding)
                    text: modelData.name
                    Accessible.name: qsTr("%1 on %2").arg(modelData.name).arg(modelData.node)
                    Accessible.selected: selected
                    onClicked: page.chooseWorkspace(modelData.machinePosition, modelData.rootPosition)

                    contentItem: RowLayout {
                        ColumnLayout {
                            Layout.fillWidth: true
                            spacing: 2

                            Label {
                                Layout.fillWidth: true
                                text: choice.text
                                textFormat: Text.PlainText
                                elide: Text.ElideRight
                                color: page.theme.textColor
                            }

                            Label {
                                Layout.fillWidth: true
                                text: choice.modelData.node
                                textFormat: Text.PlainText
                                elide: Text.ElideRight
                                font.pointSize: 9
                                color: page.theme.mutedColor
                            }
                        }

                        Label {
                            visible: choice.selected
                            text: "✓"
                            color: page.theme.onlineColor
                            Accessible.ignored: true
                        }
                    }

                    background: Rectangle {
                        radius: 8
                        color: choice.selected || choice.down ? page.theme.selectionColor : "transparent"
                        border.width: choice.activeFocus ? 2 : 0
                        border.color: page.theme.accentColor
                    }
                }
            }
        }
    }

    ColumnLayout {
        id: resourceList

        visible: (!page.readingFile || page.splitEditor) && !page.readingDiff
        width: page.splitEditor ? Math.min(310, parent.width / 3)
            : Math.max(0, Math.min(840, parent.width - 2 * page.theme.gutter))
        x: page.splitEditor ? page.theme.gutter : (parent.width - width) / 2
        anchors.top: parent.top
        anchors.bottom: parent.bottom
        anchors.topMargin: page.theme.gutter
        anchors.bottomMargin: page.theme.gutter
        spacing: page.theme.pageSpacing

        RowLayout {
            visible: !page.usesRoot && page.section !== "system"
            Layout.fillWidth: true

            Label {
                Layout.fillWidth: true
                text: page.sectionTitle()
                color: page.theme.textColor
                font.pointSize: page.theme.headingSize
                font.weight: Font.DemiBold
                Accessible.role: Accessible.Heading
            }

            ViewButton {
                text: qsTr("Refresh")
                enabled: page.canRefresh
                onClicked: page.refresh()
            }
        }

        DockpipeTargetPicker {
            visible: !page.usesRoot && !(page.section === "system" && page.theme.machineContext && page.canLoad)
            Layout.fillWidth: true
            Layout.minimumHeight: page.theme.touchTarget
            theme: page.theme
            model: page.machines.map(entry => entry.target.node)
            currentIndex: page.machineIndex
            contextLabel: qsTr("Machine")
            displayText: currentIndex >= 0 ? currentText : qsTr("Choose a machine")
            enabled: !transport.busy && count > 0
            onActivated: index => {
                page.machineIndex = index
                page.selectRoot()
            }
        }

        RowLayout {
            Layout.fillWidth: true
            visible: page.section === "files" && page.canLoad

            ToolButton {
                visible: page.section === "files" && page.folderPath.length > 0
                enabled: !transport.busy
                Layout.minimumWidth: page.theme.touchTarget
                Layout.minimumHeight: page.theme.touchTarget
                text: "‹"
                font.pointSize: 20
                Accessible.name: qsTr("Go up one folder")
                onClicked: page.goUp()
            }

            MobileWorkspaceHeading {
                objectName: "fileWorkspaceHeader"
                Layout.fillWidth: true
                Layout.minimumWidth: 0
                theme: page.theme
                text: page.workspaceName
                subtitle: page.folderPath
                titleSize: page.folderPath.length ? 17 : 24
                enabled: page.canSwitchWorkspace
                onClicked: page.openWorkspacePicker()
            }
        }

        TextField {
            id: filterEditor

            objectName: "filterWorkspaceFiles"
            visible: page.canFilterFiles && page.filteringFiles
            Layout.fillWidth: true
            Layout.minimumHeight: page.theme.touchTarget
            text: page.fileFilter
            placeholderText: qsTr("Filter this page")
            Accessible.name: placeholderText
            EnterKey.type: Qt.EnterKeyDone
            onAccepted: {
                focus = false
                Qt.inputMethod.hide()
            }
            inputMethodHints: Qt.ImhNoPredictiveText | Qt.ImhNoAutoUppercase
            onTextEdited: page.fileFilter = text
            Keys.onEscapePressed: page.toggleFileFilter()
        }

        Label {
            Layout.fillWidth: true
            visible: text.length > 0
            text: transport.busy && !systemMetrics.sample ? qsTr("Loading…") : page.message
            textFormat: Text.PlainText
            wrapMode: Text.Wrap
            color: page.theme.mutedColor
        }

        ViewButton {
            objectName: "chooseWorkspace"
            visible: page.usesRoot && !page.canLoad && !transport.busy && page.machines.length > 0
            text: qsTr("Choose workspace")
            onClicked: page.openWorkspacePicker()
        }

        Label {
            Layout.fillWidth: true
            visible: text.length > 0 && page.section !== "git"
            text: page.resultSummary
            textFormat: Text.PlainText
            wrapMode: Text.Wrap
            color: page.theme.mutedColor
        }

        ListView {
            id: inventory

            objectName: "workspaceResourceList"
            Layout.fillWidth: true
            Layout.fillHeight: true
            visible: page.section === "files" || page.section === "containers"
            clip: true
            model: page.visibleRows
            spacing: page.usesRoot ? 0 : 6
            ScrollBar.vertical: ScrollBar {}

            delegate: ItemDelegate {
                id: row

                required property var modelData
                readonly property bool canOpen: (page.section === "files" || page.section === "git") && Boolean(modelData.path)
                readonly property var containerFields: page.section === "containers" && modelData.detail
                    ? modelData.detail.split("\n") : []

                width: inventory.width
                padding: page.usesRoot ? 8 : 10
                implicitHeight: Math.max(page.theme.touchTarget, contentItem.implicitHeight + 2 * padding)
                text: modelData.title
                Accessible.description: modelData.detail
                onClicked: {
                    if (!canOpen || transport.busy)
                        return

                    if (modelData.directory) {
                        page.folderPath = modelData.path
                        page.fileFilter = ""
                        page.load(page.folderPath, "", "")
                    } else if (page.readingFile && page.filePath !== modelData.path) {
                        const nextPath = modelData.path
                        page.leaveFile(() => page.openFile(nextPath))
                    } else if (!page.readingFile) {
                        page.openFile(modelData.path)
                    }
                }

                background: Rectangle {
                    radius: page.usesRoot ? 4 : 8
                    color: row.down ? page.theme.selectionColor
                        : page.readingFile && row.modelData.path === page.filePath ? page.theme.selectionColor
                        : page.usesRoot ? "transparent" : page.theme.surfaceColor
                    border.width: !page.usesRoot || row.activeFocus ? 1 : 0
                    border.color: row.activeFocus ? page.theme.accentColor : page.theme.borderColor

                    Rectangle {
                        visible: page.usesRoot
                        anchors.left: parent.left
                        anchors.right: parent.right
                        anchors.bottom: parent.bottom
                        height: 1
                        color: page.theme.borderColor
                    }
                }

                contentItem: RowLayout {
                    spacing: 12

                    Canvas {
                        visible: page.section === "files"
                        Layout.preferredWidth: 22
                        Layout.preferredHeight: 22
                        Accessible.ignored: true

                        onPaint: {
                            const drawing = getContext("2d")
                            drawing.clearRect(0, 0, width, height)
                            drawing.strokeStyle = row.modelData.directory ? "#90bddf" : page.theme.mutedColor
                            drawing.lineWidth = 1.4
                            drawing.lineJoin = "round"
                            drawing.beginPath()
                            if (row.modelData.directory) {
                                drawing.moveTo(2, 18)
                                drawing.lineTo(2, 5)
                                drawing.lineTo(9, 5)
                                drawing.lineTo(11, 7)
                                drawing.lineTo(20, 7)
                                drawing.lineTo(20, 18)
                                drawing.closePath()
                            } else {
                                drawing.moveTo(5, 20)
                                drawing.lineTo(5, 2)
                                drawing.lineTo(13, 2)
                                drawing.lineTo(18, 7)
                                drawing.lineTo(18, 20)
                                drawing.closePath()
                                drawing.moveTo(13, 2)
                                drawing.lineTo(13, 7)
                                drawing.lineTo(18, 7)
                                drawing.moveTo(8, 11)
                                drawing.lineTo(15, 11)
                                drawing.moveTo(8, 15)
                                drawing.lineTo(15, 15)
                            }
                            drawing.stroke()
                        }
                    }

                    ColumnLayout {
                        Layout.fillWidth: true
                        spacing: 3

                        Label {
                            Layout.fillWidth: true
                            text: row.text
                            font.family: page.theme.interfaceFontFamily
                            font.pixelSize: 16
                            textFormat: Text.PlainText
                            wrapMode: Text.Wrap
                            font.weight: Font.Medium
                            color: page.theme.textColor
                        }

                        Label {
                            Layout.fillWidth: true
                            text: {
                                if (row.containerFields.length > 1)
                                    return row.containerFields.slice(1).join("\n")
                                return row.containerFields.length === 1 || row.canOpen ? "" : row.modelData.detail
                            }
                            visible: text.length > 0
                            textFormat: Text.PlainText
                            wrapMode: Text.Wrap
                            color: page.theme.mutedColor
                        }
                    }

                    Label {
                        visible: row.canOpen && !row.modelData.directory
                        Layout.maximumWidth: inventory.width * 0.33
                        elide: Text.ElideRight
                        text: row.modelData.detail
                        color: page.theme.mutedColor
                        font.pointSize: 9
                        Accessible.ignored: true
                    }

                    Label {
                        Layout.maximumWidth: inventory.width * 0.33
                        visible: text.length > 0
                        text: row.canOpen ? "›" : row.containerFields[0] || ""
                        color: row.canOpen ? page.theme.mutedColor : page.theme.textColor
                        textFormat: Text.PlainText
                        elide: Text.ElideRight
                        padding: row.containerFields.length > 0 ? 5 : 0
                        Accessible.ignored: true

                        background: Rectangle {
                            visible: row.containerFields.length > 0
                            radius: 5
                            color: /^running\b/i.test(row.containerFields[0] || "") ? "#234331" : page.theme.backgroundColor
                        }
                    }
                }
            }
        }

        RowLayout {
            Layout.fillWidth: true
            visible: page.section === "git" && !page.theme.useBottomTools
            spacing: 0

            DockpipeSectionTab {
                Layout.fillWidth: true
                theme: page.theme
                checkable: false
                selected: page.gitMode === "changes"
                text: qsTr("Changes")
                onClicked: page.setGitMode("changes")
            }

            DockpipeSectionTab {
                Layout.fillWidth: true
                theme: page.theme
                checkable: false
                selected: page.gitMode === "history"
                text: qsTr("History")
                onClicked: page.setGitMode("history")
            }
        }

        DockpipeActionButton {
            Layout.alignment: Qt.AlignLeft
            visible: Qt.platform.os === "ios" && page.section === "git" && page.canLoad
            enabled: !hostedReviewReader.busy && !hostedReviewCancellation.busy
            theme: page.theme
            text: qsTr("Open pull request…")
            onClicked: {
                hostedReviewDialog.repositories = []
                hostedReviewDialog.connected = false
                hostedReviewDialog.message = ""
                reviewNumber.clear()
                hostedReviewDialog.target = page.selectedMachine.target
                hostedReviewDialog.root = page.selectedRoot.id
                hostedReviewDialog.open()
                hostedReviewDialog.request({ view: "git-hosted-review", target: hostedReviewDialog.target,
                    root: hostedReviewDialog.root })
            }
        }

        MobileGitChanges {
            Layout.fillWidth: true
            Layout.fillHeight: true
            visible: page.section === "git" && page.gitMode === "changes" && page.gitBranch.length > 0
            theme: page.theme
            branch: page.gitBranch
            workspace: page.workspaceName
            files: visible ? page.rows : []
            notice: page.gitNotice
            ready: !transport.busy
            onChangeRequested: (file, comparison) => page.openGitDiff(file, comparison)
            onWorkspaceRequested: page.openWorkspacePicker()
        }

        MobileGitHistory {
            Layout.fillWidth: true
            Layout.fillHeight: true
            visible: page.section === "git" && page.gitMode === "history" && page.canLoad
            theme: page.theme
            workspace: page.workspaceName
            branch: page.historyBranch || page.gitBranch
            commits: page.historyCommits
            busy: gitHistoryReader.busy
            message: page.historyError
            hasMore: page.historyHasMore
            onCommitRequested: commit => page.openGitCommit(commit)
            onMoreRequested: page.loadGitHistory(false)
            onWorkspaceRequested: page.openWorkspacePicker()
        }

        RemoteSystemMetrics {
            id: systemMetrics

            Layout.fillWidth: true
            Layout.fillHeight: true
            visible: page.section === "system"
            theme: page.theme
            machineName: page.theme.machineContext && page.selectedMachine ? page.selectedMachine.target.node : ""
        }

        MobileTerminalPane {
            id: terminalPane

            Layout.fillWidth: true
            Layout.fillHeight: true
            Layout.bottomMargin: keyboardOverlap
            visible: page.section === "terminal" && (page.canLoad || locked)
            theme: page.theme
            target: page.selectedMachine ? page.selectedMachine.target : null
            restricted: page.selectedRoot !== null && Boolean(page.selectedRoot.restricted_terminal)
            workspace: page.selectedRoot ? page.selectedRoot.id : ""
            workspaceLabel: page.workspaceName
            epoch: page.selectedMachine ? page.selectedMachine.epoch || "" : ""
            pageActive: page.active && page.section === "terminal" && page.canLoad
            signedIn: page.signedIn
        }

        ViewButton {
            visible: page.nextAfter.length > 0 && !page.readingFile
            enabled: !transport.busy
            text: qsTr("Next page")
            onClicked: page.load(page.folderPath, page.nextAfter, page.revision)
        }
    }

    MobileGitDiff {
        id: diffView
        anchors.fill: parent
        visible: page.readingDiff
        theme: page.theme
        change: page.diffChange
        commit: page.diffCommit
        comparison: page.diffComparison
        hasHead: page.gitHasHead
        result: gitReader.result
        busy: gitReader.busy
        writing: page.savingGit
        writeAllowed: page.selectedRoot !== null && Boolean(page.selectedRoot.git_write)
        writeError: page.gitIndexError
        onIndexActionRequested: action => page.updateGitIndex(action)
        onComparisonRequested: mode => page.openGitDiff(page.diffChange, mode)
        onBackRequested: page.closeGitDiff()
        onRefreshRequested: {
            page.closeGitDiff()
            page.refresh()
        }
    }

    FocusScope {
        id: readerPage

        readonly property rect keyboardArea: Qt.inputMethod.keyboardRectangle
        readonly property bool keyboardShown: Qt.inputMethod.visible && fileEditor.activeFocus
        readonly property real keyboardOverlap: keyboardShown && keyboardArea.y > 0
            ? Math.max(0, mapToItem(null, 0, height).y - keyboardArea.y) : 0
        readonly property int currentLine: codeDocument.lineNumberAt(fileEditor.cursorPosition)

        objectName: "remoteFileReader"
        anchors.left: page.splitEditor ? resourceList.right : parent.left
        anchors.leftMargin: page.splitEditor ? page.theme.gutter : 0
        anchors.right: parent.right
        anchors.top: parent.top
        anchors.bottom: parent.bottom
        visible: page.readingFile
        Keys.onBackPressed: page.leaveFile()
        Keys.onEscapePressed: page.leaveFile()

        Shortcut {
            sequences: [StandardKey.Save]
            enabled: readerPage.visible && page.canSaveFile
            onActivated: page.saveFile()
        }

        MobileCodeDocument {
            id: codeDocument

            editorDocument: fileEditor.textDocument
            fileName: page.fileRevision.length > 0 ? page.fileName : ""
        }

        ColumnLayout {
            anchors.fill: parent
            anchors.bottomMargin: readerPage.keyboardOverlap
            spacing: 0

            Label {
                Layout.fillWidth: true
                visible: text.length > 0
                padding: page.theme.gutter
                text: {
                    if (page.fileError.length > 0)
                        return page.fileError
                    if (fileReader.busy || page.fileRequestPending)
                        return qsTr("Opening file…")
                    if (page.fileMixedEOL)
                        return qsTr("Read only · mixed line endings")
                    return page.canEditFile ? "" : qsTr("Read only")
                }
                textFormat: Text.PlainText
                wrapMode: Text.Wrap
                color: page.theme.mutedColor
                background: Rectangle {
                    color: page.theme.surfaceColor
                }
            }

            ViewButton {
                visible: page.fileRevisionConflict
                enabled: !fileConflictReader.busy
                Layout.leftMargin: page.theme.gutter
                text: qsTr("Review current file")
                onClicked: page.reviewFileConflict()
            }

            ViewButton {
                visible: !fileReader.busy && page.fileRevision.length === 0 && page.fileError.length > 0
                Layout.leftMargin: page.theme.gutter
                text: qsTr("Try again")
                onClicked: page.openFile(page.filePath)
            }

            RowLayout {
                Layout.fillWidth: true
                Layout.fillHeight: true
                spacing: 0

                Rectangle {
                    id: gutter

                    readonly property real scrollTop: fileView.contentItem.contentY
                    readonly property var lines: {
                        if (!visible || fileEditor.length === 0)
                            return visible ? codeDocument.visibleLines(0, 0) : []

                        const editorX = fileEditor.leftPadding
                        const first = fileEditor.positionAt(editorX, Math.max(scrollTop, 0))
                        const viewportBottom = scrollTop + height
                        const textBottom = fileEditor.topPadding + fileEditor.contentHeight
                        const last = viewportBottom >= textBottom ? fileEditor.length
                            : fileEditor.positionAt(editorX, viewportBottom)
                        return codeDocument.visibleLines(first, Math.max(first, last))
                    }

                    visible: page.fileRevision.length > 0
                    Layout.fillHeight: true
                    Layout.preferredWidth: Math.max(38, String(codeDocument.blockCount).length * 8 + 20)
                    clip: true
                    color: page.theme.surfaceColor
                    Accessible.ignored: true

                    Repeater {
                        model: gutter.lines

                        Label {
                            required property var modelData
                            readonly property rect lineRect: fileEditor.positionToRectangle(modelData.position)
                            objectName: "code-line-" + modelData.number
                            x: 0
                            y: lineRect.y - gutter.scrollTop
                            width: gutter.width - 1
                            height: lineRect.height
                            rightPadding: 8
                            text: String(modelData.number)
                            horizontalAlignment: Text.AlignRight
                            verticalAlignment: Text.AlignVCenter
                            font: fileEditor.font
                            color: modelData.number === readerPage.currentLine ? page.theme.accentColor : page.theme.mutedColor
                            Accessible.ignored: true
                        }
                    }

                    Rectangle {
                        anchors.right: parent.right
                        width: 1
                        height: parent.height
                        color: page.theme.borderColor
                    }
                }

                ScrollView {
                    id: fileView

                    Layout.fillWidth: true
                    Layout.fillHeight: true
                    clip: true
                    contentWidth: availableWidth
                    ScrollBar.horizontal.policy: ScrollBar.AlwaysOff

                    Basic.TextArea {
                        id: fileEditor

                        objectName: "remoteFileContents"
                        visible: page.fileRevision.length > 0
                        textFormat: TextEdit.PlainText
                        font: codeDocument.editorFont
                        readOnly: !page.canEditFile || page.savingFile
                        wrapMode: TextEdit.Wrap
                        color: page.theme.textColor
                        selectByMouse: true
                        topPadding: 12
                        bottomPadding: 12
                        leftPadding: 10
                        rightPadding: 12
                        inputMethodHints: Qt.ImhNoAutoUppercase | Qt.ImhNoPredictiveText
                        placeholderText: page.canEditFile ? qsTr("Start typing…") : qsTr("Empty file")
                        Accessible.name: qsTr("File contents")

                        background: Rectangle {
                            color: page.theme.backgroundColor

                            Rectangle {
                                visible: fileEditor.activeFocus && page.fileRevision.length > 0
                                y: fileEditor.cursorRectangle.y
                                width: parent.width
                                height: fileEditor.cursorRectangle.height
                                color: page.theme.surfaceColor
                                opacity: 0.55
                            }
                        }
                    }
                }
            }

            Rectangle {
                visible: page.fileRevision.length > 0 && !readerPage.keyboardShown
                Layout.fillWidth: true
                Layout.preferredHeight: 25
                color: page.theme.surfaceColor

                RowLayout {
                    anchors.fill: parent
                    anchors.leftMargin: 10
                    anchors.rightMargin: 10

                    Label {
                        Layout.fillWidth: true
                        text: {
                            if (page.fileMixedEOL)
                                return qsTr("UTF-8 · Mixed line endings")
                            return page.fileCRLF ? qsTr("UTF-8 · CRLF") : qsTr("UTF-8 · LF")
                        }
                        color: page.theme.mutedColor
                        font.pointSize: 9
                    }

                    Label {
                        text: qsTr("Line %1 of %2").arg(readerPage.currentLine).arg(codeDocument.blockCount)
                        color: page.theme.mutedColor
                        font.pointSize: 9
                    }
                }
            }

            Rectangle {
                visible: page.canEditFile && readerPage.keyboardShown
                Layout.fillWidth: true
                Layout.preferredHeight: page.theme.touchTarget
                color: page.theme.surfaceColor

                RowLayout {
                    anchors.fill: parent
                    anchors.leftMargin: 4
                    anchors.rightMargin: 4
                    spacing: 2

                    EditorKey {
                        text: qsTr("Undo")
                        enabled: fileEditor.canUndo && !page.savingFile
                        onClicked: fileEditor.undo()
                    }

                    EditorKey {
                        text: qsTr("Redo")
                        enabled: fileEditor.canRedo && !page.savingFile
                        onClicked: fileEditor.redo()
                    }

                    Repeater {
                        model: [
                            { keys: "{}", label: qsTr("Insert braces") },
                            { keys: "[]", label: qsTr("Insert brackets") },
                            { keys: "()", label: qsTr("Insert parentheses") }
                        ]

                        EditorKey {
                            required property var modelData
                            text: modelData.keys
                            Accessible.name: modelData.label
                            enabled: !page.savingFile
                            onClicked: {
                                const position = fileEditor.cursorPosition
                                fileEditor.insert(position, modelData.keys)
                                fileEditor.cursorPosition = position + 1
                            }
                        }
                    }
                }
            }
        }
    }

    component EditorKey: ToolButton {
        id: key

        Layout.fillWidth: true
        Layout.fillHeight: true
        Layout.minimumWidth: page.theme.touchTarget
        Layout.minimumHeight: page.theme.touchTarget
        focusPolicy: Qt.NoFocus

        contentItem: Label {
            text: key.text
            horizontalAlignment: Text.AlignHCenter
            verticalAlignment: Text.AlignVCenter
            color: key.enabled ? page.theme.textColor : page.theme.disabledColor
            font.pixelSize: 14
            font.weight: Font.DemiBold
        }

        background: Rectangle {
            radius: 7
            color: key.down ? page.theme.selectionColor : "transparent"
        }
    }

    component ViewButton: DockpipeActionButton {
        theme: page.theme
    }

}
