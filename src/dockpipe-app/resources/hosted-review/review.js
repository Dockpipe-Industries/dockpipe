"use strict";

const byId = id => document.getElementById(id);
const reviewSection = byId("review");
const overview = byId("overview");
const changes = byId("changes");
const tabs = [...document.querySelectorAll("[data-view]")];
const viewScroll = { overview: 0, changes: 0 };
let activeView = "overview";
const allowedTags = new Set([
  "A", "B", "BLOCKQUOTE", "BR", "CAPTION", "CODE", "DD", "DEL", "DETAILS", "DIV",
  "DL", "DT", "EM", "H1", "H2", "H3", "H4", "H5", "HR", "I", "IMG", "KBD",
  "LI", "OL", "P", "PICTURE", "PRE", "S", "SMALL", "SOURCE", "SPAN", "STRONG",
  "SUB", "SUMMARY", "SUP", "TABLE", "TBODY", "TD", "TH", "THEAD", "TR", "UL"
]);
const omitTags = new Set(["EMBED", "IFRAME", "MATH", "OBJECT", "SCRIPT", "STYLE", "SVG", "TEMPLATE"]);
const imageHosts = new Set(["avatars.githubusercontent.com", "user-images.githubusercontent.com", "private-user-images.githubusercontent.com"]);
const providerNames = {
  github: "GitHub",
  gitlab: "GitLab",
  bitbucket: "Bitbucket",
  "azure-devops": "Azure DevOps"
};
let labels;
let date;

function label(key, ...values) {
  return labels[key].replace(/%([1-9])/g, (placeholder, index) => values[Number(index) - 1] ?? placeholder);
}

function applyLanguage(ui) {
  labels = ui.labels;
  const root = document.documentElement;
  root.lang = ui.locale;
  root.dir = ui.rtl ? "rtl" : "ltr";
  date = new Intl.DateTimeFormat(ui.locale, { month: "short", day: "numeric", year: "numeric" });
  document.title = label("pageTitle");
  for (const node of document.querySelectorAll("[data-label]")) node.textContent = label(node.dataset.label);
  for (const node of document.querySelectorAll("[data-aria-label]"))
    node.setAttribute("aria-label", label(node.dataset.ariaLabel));
}

function element(tag, text, className) {
  const node = document.createElement(tag);
  if (text !== undefined) node.textContent = text;
  if (className) node.className = className;
  return node;
}

function httpsUrl(value, base) {
  try {
    const url = new URL(value, base);
    if (url.protocol === "https:" && !url.username && !url.password) return url;
  } catch {
    return null;
  }
  return null;
}

function imageUrl(value, base) {
  const url = httpsUrl(value, base);
  if (url && imageHosts.has(url.hostname) && !url.port) return url.href;
  return "";
}

function link(label, href) {
  const anchor = element("a", label);
  const url = httpsUrl(href);
  if (url) {
    anchor.href = url.href;
    anchor.target = "_blank";
    anchor.rel = "noopener noreferrer";
  }
  return anchor;
}

function safeComment(html, fallback, location) {
  if (typeof html !== "string" || !html.length) {
    return document.createTextNode(fallback || "");
  }

  // The template is inert. Rebuild an allowlisted tree rather than inserting
  // provider HTML into the live document. Keep reading order and disclosures.
  const template = element("template");
  template.innerHTML = html;
  const fragment = document.createDocumentFragment();
  const pendingImages = [];

  function appendChildren(source, target) {
    for (const child of source.childNodes) {
      if (child.nodeType === Node.TEXT_NODE) {
        target.append(document.createTextNode(child.textContent));
        continue;
      }
      if (child.nodeType !== Node.ELEMENT_NODE || omitTags.has(child.tagName)) continue;
      if (child.tagName === "INPUT" && child.type === "checkbox") {
        const marker = element("input");
        marker.type = "checkbox";
        marker.checked = child.hasAttribute("checked");
        marker.disabled = true;
        marker.setAttribute("aria-label", label(marker.checked ? "completedTask" : "pendingTask"));
        target.append(marker);
        continue;
      }
      if (!allowedTags.has(child.tagName)) {
        appendChildren(child, target);
        continue;
      }

      const output = element(child.localName);
      if (child.tagName === "A") {
        const url = httpsUrl(child.getAttribute("href"), location);
        if (url && child.hasAttribute("href")) {
          output.href = url.href;
          output.rel = "noopener noreferrer";
          output.target = "_blank";
        }
      }
      if (child.tagName === "DETAILS" && child.open) output.open = true;
      if (child.tagName === "OL") {
        const rawStart = child.getAttribute("start")?.trim() || "";
        if (/^[+-]?[0-9]{1,10}$/.test(rawStart)) {
          const start = Number(rawStart);
          if (start >= -2147483648 && start <= 2147483647) output.start = start;
        }
      }
      if (child.tagName === "IMG") {
        output.alt = child.alt;
        const sourceUrl = imageUrl(child.getAttribute("src"), location);
        if (!sourceUrl) {
          if (output.alt) target.append(document.createTextNode(output.alt));
          continue;
        }
        output.referrerPolicy = "no-referrer";
        output.loading = "lazy";
        pendingImages.push(() => { output.src = sourceUrl; });
      }
      if (child.tagName === "SOURCE") {
        if (target.localName !== "picture") continue;
        const sourceUrl = imageUrl(child.getAttribute("srcset"), location);
        const media = child.getAttribute("media");
        if (!sourceUrl || !["(prefers-color-scheme: dark)", "(prefers-color-scheme: light)"].includes(media)) continue;
        output.media = media;
        pendingImages.push(() => { output.srcset = sourceUrl; });
      }
      appendChildren(child, output);
      if (child.tagName === "TABLE") {
        const table = element("div", undefined, "table-wrap");
        table.append(output);
        target.append(table);
      } else {
        target.append(output);
      }
    }
  }

  appendChildren(template.content, fragment);
  if (pendingImages.length) {
    const loadImages = element("button", label("loadImages"));
    loadImages.type = "button";
    loadImages.addEventListener("click", () => {
      for (const load of pendingImages) load();
      loadImages.remove();
    }, { once: true });
    fragment.prepend(loadImages);
  }
  return fragment;
}

function authorName(user) {
  return user?.login || label("unknownAuthor");
}

function reviewStateLabel(state) {
  switch (state) {
    case "APPROVED": return label("approved");
    case "CHANGES_REQUESTED": return label("changesRequested");
    case "COMMENTED": return label("commented");
    case "DISMISSED": return label("dismissed");
    default: return label("submitted");
  }
}

function commentCard(comment, isReview = false) {
  const item = element("article", undefined, "activity-card");
  const header = element("header", undefined, "activity-header");
  const avatar = imageUrl(comment.user?.avatar_url);
  if (avatar) {
    const image = element("img");
    image.alt = "";
    image.loading = "lazy";
    image.referrerPolicy = "no-referrer";
    image.src = avatar;
    header.append(image);
  }
  header.append(element("strong", authorName(comment.user).replace(/\[bot\]$/, "")));
  if (comment.user?.type === "Bot") header.append(element("span", label("bot"), "metadata"));
  if (isReview) header.append(element("span", reviewStateLabel(comment.state), "metadata"));
  const authoredAt = isReview ? comment.submitted_at : comment.created_at;
  if (authoredAt) {
    const timestamp = new Date(authoredAt);
    if (Number.isFinite(timestamp.getTime())) header.append(element("time", date.format(timestamp), "metadata"));
  }
  header.append(link(label(isReview ? "openReview" : "openThread"), comment.html_url));

  const body = element("div", undefined, "activity-body markdown");
  body.append(safeComment(comment.body_html, comment.body, comment.html_url));
  item.append(header, body);
  return item;
}

function setView(name) {
  if (name === activeView) return;

  viewScroll[activeView] = window.scrollY;
  activeView = name;
  overview.hidden = name !== "overview";
  changes.hidden = name !== "changes";
  for (const button of tabs) button.setAttribute("aria-pressed", String(button.dataset.view === name));
  window.scrollTo(0, viewScroll[name]);
}
for (const button of tabs) button.addEventListener("click", () => setView(button.dataset.view));

function detailList(title, entries) {
  const section = element("section");
  section.append(element("h2", title));
  const list = element("ul");
  for (const entry of entries) {
    const row = element("li");
    if (entry.url) row.append(link(entry.name, entry.url));
    else row.append(element("span", entry.name));
    if (entry.status) row.append(element("div", entry.status, "metadata"));
    list.append(row);
  }
  section.append(list);
  return section;
}

function groupReviewThreads(comments) {
  const replies = new Map();
  const roots = [];
  const known = new Set(comments.map(comment => comment.id));
  for (const comment of comments) {
    if (known.has(comment.in_reply_to_id)) {
      const list = replies.get(comment.in_reply_to_id) || [];
      list.push(comment);
      replies.set(comment.in_reply_to_id, list);
    } else {
      roots.push(comment);
    }
  }
  return { roots, replies };
}

function threadCard(root, replies, label) {
  const container = element("details", undefined, "activity-card");
  const summary = element("summary", label, "activity-body");
  container.append(summary, commentCard(root));
  const emitted = new Set([root.id]);
  const pending = [...(replies.get(root.id) || [])];
  for (let index = 0; index < pending.length; index++) {
    const comment = pending[index];
    if (emitted.has(comment.id)) continue;
    emitted.add(comment.id);
    container.append(commentCard(comment));
    pending.push(...(replies.get(comment.id) || []));
  }
  return container;
}

function diffRow(kind, before, after, text) {
  const row = element("div", undefined, "diff-row diff-text " + kind);
  if (kind !== "hunk") {
    row.append(element("span", before, "numbers"), element("span", after, "numbers"));
  }
  row.append(element("span", text));
  return row;
}

function setupChanges(review, files, threads, providerName, diffPinned) {
  const fileList = byId("file-list");
  const diff = byId("diff");
  const { roots, replies } = groupReviewThreads(threads);
  const currentPaths = new Set(files.map(file => file.filename));
  const hasAllFiles = files.length === review.changed_files;
  const previousPaths = new Set();
  if (hasAllFiles) {
    for (const file of files) {
      if (file.previous_filename && !currentPaths.has(file.previous_filename))
        previousPaths.add(file.previous_filename);
    }
  }

  fileList.replaceChildren();
  diff.replaceChildren();
  changes.classList.remove("file-open");
  const buttons = [];
  let fileListScroll = 0;

  function showFile(file, button, fromClick) {
    for (const entry of buttons) entry.removeAttribute("aria-current");
    button.setAttribute("aria-current", "true");
    const filesLabel = label("files");
    const backLabel = document.documentElement.dir === "rtl" ? filesLabel + " →" : "← " + filesLabel;
    const back = element("button", backLabel, "back");
    back.addEventListener("click", () => {
      changes.classList.remove("file-open");
      button.focus({ preventScroll: true });
      window.scrollTo(0, fileListScroll);
      const bounds = button.getBoundingClientRect();
      if (bounds.top < 0 || bounds.bottom > window.innerHeight)
        button.scrollIntoView({ block: "nearest" });
    });
    const heading = element("h2", file.filename);
    heading.tabIndex = -1;
    const toolbar = element("header", undefined, "diff-heading");
    toolbar.append(back, heading);
    diff.replaceChildren(toolbar);

    const patch = element("div", undefined, "diff-body");
    const threadsInFile = roots.filter(comment =>
      comment.path === file.filename ||
      (comment.path === file.previous_filename && previousPaths.has(comment.path)));
    const placed = new Set();
    let left = 0;
    let right = 0;
    let segment = null;

    function appendDiff(row) {
      if (!segment) {
        const scroller = element("div", undefined, "diff-scroller");
        segment = element("div", undefined, "diff-segment");
        scroller.append(segment);
        patch.append(scroller);
      }
      segment.append(row);
    }

    if (file.patch) {
      for (const line of file.patch.split("\n")) {
        const hunk = /^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@/.exec(line);
        if (hunk) {
          left = Number(hunk[1]);
          right = Number(hunk[2]);
          appendDiff(diffRow("hunk", "", "", line));
          continue;
        }
        const addition = line.startsWith("+");
        const removal = line.startsWith("-");
        const context = line.startsWith(" ");
        const before = removal || context ? left++ : "";
        const after = addition || context ? right++ : "";
        appendDiff(diffRow(addition ? "add" : removal ? "remove" : "", before, after, line || " "));

        for (const comment of threadsInFile) {
          if (!diffPinned || placed.has(comment.id) || !comment.line || comment.commit_id !== review.head.sha) continue;
          const renderedLine = comment.side === "LEFT" ? before : after;
          if (comment.line !== renderedLine) continue;
          placed.add(comment.id);
          segment = null;
          patch.append(threadCard(comment, replies, label("reviewThread", authorName(comment.user))));
        }
      }
    } else {
      patch.append(element("p", label("noTextDiff", providerName), "activity-body"));
    }
    diff.append(patch);

    const unplaced = threadsInFile.filter(comment => !placed.has(comment.id));
    if (unplaced.length) {
      const other = element("section", undefined, "activity-links");
      other.append(element("h2", label("outsideDiff")));
      for (const comment of unplaced) {
        const line = comment.original_line || comment.line;
        const caption = line ? label("originalLine", line, authorName(comment.user)) : authorName(comment.user);
        other.append(threadCard(comment, replies, caption));
      }
      diff.append(other);
    }

    if (fromClick) {
      if (!changes.classList.contains("file-open")) fileListScroll = window.scrollY;
      changes.classList.add("file-open");
      const focusTarget = getComputedStyle(back).display === "none" ? heading : back;
      focusTarget.focus({ preventScroll: true });
      toolbar.scrollIntoView({ block: "start" });
    }
  }

  for (const file of files) {
    const name = file.filename.split("/").pop();
    const button = element("button", name);
    button.type = "button";
    button.title = file.filename;
    button.append(element("span", file.filename, "metadata"));
    button.addEventListener("click", () => showFile(file, button, true));
    buttons.push(button);
    fileList.append(button);
  }
  if (files.length) {
    showFile(files[0], buttons[0], false);
  } else {
    fileList.append(element("p", label("noChangedFiles"), "metadata"));
  }

  const otherThreads = roots.filter(comment => !currentPaths.has(comment.path) && !previousPaths.has(comment.path));
  if (otherThreads.length) {
    const other = element("section", undefined, "activity-links");
    other.append(element("h2", label("otherThreads")));
    for (const comment of otherThreads) {
      const line = comment.original_line || comment.line;
      const location = comment.path || label("fileUnavailable");
      const caption = line
        ? `${location}:${line} · ${authorName(comment.user)}`
        : `${location} · ${authorName(comment.user)}`;
      other.append(threadCard(comment, replies, caption));
    }
    fileList.append(other);
  }
}

function showReview(review, files, comments, reviews, threads, providerName, diffPinned) {
  let state = "unknown";
  if (review.merged) state = "merged";
  else if (review.draft) state = "draft";
  else if (review.state === "open" || review.state === "closed") state = review.state;
  const metadata = element("p", undefined, "metadata");
  const stateLabel = label(state);
  metadata.append(element("span", stateLabel, "pill " + state), link(`${review.base.repo.full_name} #${review.number} ↗`, review.html_url));
  byId("review-header").replaceChildren(metadata, element("h1", review.title),
    element("p", `${authorName(review.user)} · ${review.head.label} → ${review.base.label}`, "metadata"));
  byId("change-count").textContent = String(review.changed_files);
  byId("description").replaceChildren(safeComment(review.body_html, review.body || label("noDescription"), review.html_url));

  const activity = byId("activity");
  const authorFilter = byId("activity-author");
  authorFilter.replaceChildren(new Option(label("allAuthors"), ""));
  const authors = new Set([...comments, ...reviews].map(entry => authorName(entry.user)));
  for (const author of authors) {
    authorFilter.add(new Option(author.replace(/\[bot\]$/, ""), author));
  }
  authorFilter.disabled = authors.size === 0;

  function showActivity() {
    activity.replaceChildren();
    const author = authorFilter.value;
    const selectedComments = author ? comments.filter(comment => authorName(comment.user) === author) : comments;
    const selectedReviews = author ? reviews.filter(summary => authorName(summary.user) === author) : reviews;
    if (!selectedComments.length && !selectedReviews.length)
      activity.append(element("p", label("noActivity"), "metadata"));
    for (const comment of selectedComments) activity.append(commentCard(comment));
    if (comments.length < review.comments)
      activity.append(link(label("remainingComments", providerName), review.html_url));
    if (selectedReviews.length) {
      const summaries = element("section");
      summaries.append(element("h2", label("reviewSummaries")));
      for (const summary of selectedReviews) summaries.append(commentCard(summary, true));
      activity.append(summaries);
    }
  }
  authorFilter.onchange = showActivity;
  showActivity();

  const reviewers = (review.requested_reviewers || []).map(user => ({ name: authorName(user) }));
  byId("details").replaceChildren(detailList(label("requestedReviewers"), reviewers.length ? reviewers : [{ name: label("noneReported") }]));
  setupChanges(review, files, threads, providerName, diffPinned);
  reviewSection.hidden = false;
  setView("overview");
  viewScroll.overview = 0;
  viewScroll.changes = 0;
  window.scrollTo(0, 0);
}


window.showDockpipeReview = base64 => {
  const wire = new TextDecoder().decode(Uint8Array.from(atob(base64), char => char.charCodeAt(0)));
  const model = JSON.parse(wire);
  if (!model.ui?.labels) return false;
  applyLanguage(model.ui);
  const providerName = Object.prototype.hasOwnProperty.call(providerNames, model.provider) ? providerNames[model.provider] : label("provider");
  const diffPinned = model.diff_pinned === true;
  showReview(model.pull_request, model.files || [], model.comments || [], model.reviews || [],
    model.inline || [], providerName, diffPinned);

  const notices = [];
  if (!diffPinned && (model.files?.length || model.inline?.length)) {
    notices.push(label("unverifiedDiff"));
  }
  if (model.more) {
    notices.push(label("partialReview", providerName));
  }
  byId("load-status").textContent = notices.join(" ");
  return true;
};
