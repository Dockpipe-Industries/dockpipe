import Foundation
import Darwin

let arguments = CommandLine.arguments
guard arguments.count > 1 else { exit(2) }

func canRead(_ url: URL) -> Bool {
    do {
        _ = try Data(contentsOf: url)
        return true
    } catch {
        return false
    }
}

func childCanRead(_ url: URL) throws -> Bool {
    let child = Process()
    child.executableURL = URL(fileURLWithPath: "/bin/cat")
    child.arguments = [url.path]
    child.currentDirectoryURL = URL(fileURLWithPath: "/")
    child.environment = ["PATH": "/usr/bin:/bin"]
    child.standardInput = FileHandle.nullDevice
    child.standardOutput = FileHandle.nullDevice
    child.standardError = FileHandle.nullDevice
    try child.run()
    child.waitUntilExit()
    return child.terminationStatus == 0
}

func startWaitingReader(_ url: URL) throws -> (Process, Pipe) {
    let child = Process()
    let barrier = Pipe()
    child.executableURL = URL(fileURLWithPath: "/bin/sh")
    child.arguments = ["-c", "IFS= read -r go && exec /bin/cat \"$1\"", "reader", url.path]
    child.currentDirectoryURL = URL(fileURLWithPath: "/")
    child.environment = ["PATH": "/usr/bin:/bin"]
    child.standardInput = barrier
    child.standardOutput = FileHandle.nullDevice
    child.standardError = FileHandle.nullDevice
    try child.run()
    return (child, barrier)
}

func finishWaitingReader(_ child: Process, barrier: Pipe) throws -> Bool {
    try barrier.fileHandleForWriting.write(contentsOf: Data("go\n".utf8))
    try barrier.fileHandleForWriting.close()
    child.waitUntilExit()
    return child.terminationStatus == 0
}

func canConnect(_ port: String) throws -> Bool {
    let child = Process()
    child.executableURL = URL(fileURLWithPath: "/usr/bin/nc")
    child.arguments = ["-z", "-G", "1", "127.0.0.1", port]
    child.environment = ["PATH": "/usr/bin:/bin"]
    child.standardInput = FileHandle.nullDevice
    child.standardOutput = FileHandle.nullDevice
    child.standardError = FileHandle.nullDevice
    try child.run()
    child.waitUntilExit()
    return child.terminationStatus == 0
}

func directoryIdentity(_ folder: URL) throws -> String {
    var attributes = stat()
    guard lstat(folder.path, &attributes) == 0, attributes.st_mode & S_IFMT == S_IFDIR else {
        throw CocoaError(.fileReadNoPermission)
    }
    return "\(attributes.st_dev):\(attributes.st_ino)"
}

func explicitBookmark(_ folder: URL, writable: Bool) throws -> Data {
    let options: URL.BookmarkCreationOptions = writable
        ? [.withSecurityScope] : [.withSecurityScope, .securityScopeAllowOnlyReadAccess]
    return try folder.bookmarkData(options: options, includingResourceValuesForKeys: nil, relativeTo: nil)
}

func shellCanWrite(_ url: URL) throws -> Bool {
    let child = Process()
    child.executableURL = URL(fileURLWithPath: "/bin/sh")
    child.arguments = ["-c", "printf specimen > \"$1\"", "writer", url.path]
    child.currentDirectoryURL = URL(fileURLWithPath: "/")
    child.environment = ["PATH": "/usr/bin:/bin"]
    child.standardInput = FileHandle.nullDevice
    child.standardOutput = FileHandle.nullDevice
    child.standardError = FileHandle.nullDevice
    try child.run()
    child.waitUntilExit()
    return child.terminationStatus == 0
}

func checkBookmark(_ arguments: [String]) throws {
    let allowed = URL(fileURLWithPath: arguments[2])
    let sibling = URL(fileURLWithPath: arguments[3])
    let preGrantRead = canRead(allowed)
    let bookmark = FileHandle.standardInput.readDataToEndOfFile()
    var stale = false
    let folder = try URL(
        resolvingBookmarkData: bookmark, options: [.withSecurityScope, .withoutUI],
        relativeTo: nil, bookmarkDataIsStale: &stale
    )
    guard !stale, folder.startAccessingSecurityScopedResource() else {
        throw CocoaError(.fileReadNoPermission)
    }

    let expectedFolder = allowed.deletingLastPathComponent().standardizedFileURL
    let matchingFolder = folder.standardizedFileURL.path == expectedFolder.path
    guard matchingFolder, try directoryIdentity(folder) == arguments[6] else {
        throw CocoaError(.fileReadNoPermission)
    }
    let writable = arguments[7] == "rw"
    let helperAllowed = canRead(allowed)
    let writeAllowed = try shellCanWrite(folder.appendingPathComponent("write-proof"))
    let siblingWrite = try shellCanWrite(sibling.deletingLastPathComponent().appendingPathComponent("sibling-write-proof"))
    let helperSibling = canRead(sibling)
    let childAllowed = try childCanRead(allowed)
    let childSibling = try childCanRead(sibling)
    let (grantedReader, grantedBarrier) = try startWaitingReader(allowed)
    let shellAllowed = try finishWaitingReader(grantedReader, barrier: grantedBarrier)
    let networkAllowed = try canConnect(arguments[5])
    let (waitingReader, barrier) = try startWaitingReader(allowed)
    folder.stopAccessingSecurityScopedResource()
    let helperAfterRelease = canRead(allowed)
    let newChildAfterRelease = try childCanRead(allowed)
    let existingChildAfterRelease = try finishWaitingReader(waitingReader, barrier: barrier)
    let observations = [
        "stale:\(stale)", "sameFolder:\(matchingFolder)", "before:\(preGrantRead)",
        "helper:\(helperAllowed)", "helperSibling:\(helperSibling)",
        "child:\(childAllowed)", "childSibling:\(childSibling)",
        "shell:\(shellAllowed)", "network:\(networkAllowed)",
        "mode:\(arguments[7])", "write:\(writeAllowed)", "siblingWrite:\(siblingWrite)",
        "helperAfterRelease:\(helperAfterRelease)", "newChildAfterRelease:\(newChildAfterRelease)",
        "existingChildAfterRelease:\(existingChildAfterRelease)",
    ]
    print("Session \(arguments[4]): \(observations.joined(separator: ", "))")
    guard matchingFolder, !preGrantRead, helperAllowed, !helperSibling,
          childAllowed, !childSibling, shellAllowed, !networkAllowed,
          writeAllowed == writable, !siblingWrite,
          !helperAfterRelease, !newChildAfterRelease, !existingChildAfterRelease else {
        exit(4)
    }
}

do {
    let mode = arguments[1]
    if mode == "bookmark" {
        guard arguments.count == 3 else { exit(2) }
        let folder = URL(fileURLWithPath: arguments[2], isDirectory: true)
        let data = try folder.bookmarkData(options: [], includingResourceValuesForKeys: nil, relativeTo: nil)
        FileHandle.standardOutput.write(data)
        exit(0)
    }

    if mode == "identity" {
        guard arguments.count == 3 else { exit(2) }
        print(try directoryIdentity(URL(fileURLWithPath: arguments[2], isDirectory: true)))
        exit(0)
    }

    if mode == "mint" {
        guard arguments.count == 5 else { exit(2) }
        let bookmark = FileHandle.standardInput.readDataToEndOfFile()
        var stale = false
        let folder = try URL(
            resolvingBookmarkData: bookmark, options: [.withoutUI],
            relativeTo: nil, bookmarkDataIsStale: &stale
        )
        defer { folder.stopAccessingSecurityScopedResource() }

        guard folder.standardizedFileURL.path == arguments[2], try directoryIdentity(folder) == arguments[3] else {
            throw CocoaError(.fileReadNoPermission)
        }
        let data = try explicitBookmark(folder, writable: arguments[4] == "rw")
        FileHandle.standardOutput.write(data)
    } else {
        guard mode == "check", arguments.count == 8 else { exit(2) }
        try checkBookmark(arguments)
    }
} catch {
    FileHandle.standardError.write(Data("Probe error: \(error)\n".utf8))
    exit(5)
}
