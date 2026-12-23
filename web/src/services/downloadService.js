import { getBatchDownloadUrl, getStreamingDownloadUrl } from '@/api/api.js'

/**
 * Service for handling file downloads via the browser's native download
 * engine.
 *
 * Both backend endpoints respond with `Content-Disposition: attachment`, so
 * navigating to them hands the response straight to the browser's download
 * manager, which streams it to disk as bytes arrive — constant memory use
 * regardless of file size, with the browser's own progress UI. No JavaScript
 * touches the byte stream.
 *
 * History: downloads previously went through StreamSaver.js (fetch piped into
 * a service worker registered by a third-party MITM iframe). Safari blocks
 * service workers in third-party iframes, and StreamSaver's fallback
 * detection no longer recognizes modern Safari, so downloads there silently
 * did nothing. StreamSaver is also unmaintained and routed every download
 * through an externally hosted page — the native engine needs none of that.
 *
 * Outcome reporting: the browser tells the page nothing about a download that
 * starts. Only a rejected request is observable, because its error document
 * loads in the hidden iframe the request was sent to. Hence `onError` and no
 * success counterpart.
 */
export class DownloadService {
  /**
   * Download a single file.
   *
   * @param {string} filePath - Full path to the file on XRootD
   * @param {string} fileName - Display name (used for logging only; the
   *   server's Content-Disposition header names the saved file)
   * @param {(reason: string) => void} onError - Called at most once, never
   *   synchronously, if the server answers with an error instead of the file
   */
  static downloadFile(filePath, fileName, onError) {
    console.log(`Starting native browser download: ${fileName}`)
    createSinkFrame(onError).src = getStreamingDownloadUrl(filePath)
  }

  /**
   * Download multiple files as a tar (optionally gzipped) archive.
   *
   * The batch endpoint takes a POST, so the navigation is driven by a hidden
   * form submission (`basePath` + repeated `files` fields — the backend
   * accepts this alongside JSON).
   *
   * @param {string} basePath - Current directory path on XRootD
   * @param {string[]} files - File names to include in the archive
   * @param {(reason: string) => void} onError - See downloadFile
   */
  static downloadBatch(basePath, files, onError) {
    console.log(`Starting native browser batch download: ${files.length} files from ${basePath}`)
    const form = document.createElement('form')
    form.method = 'POST'
    form.action = getBatchDownloadUrl()
    form.target = createSinkFrame(onError).name
    form.hidden = true
    const addField = (name, value) => {
      const input = document.createElement('input')
      input.type = 'hidden'
      input.name = name
      input.value = value
      form.appendChild(input)
    }
    addField('basePath', basePath)
    for (const f of files) addField('files', f)
    document.body.appendChild(form)
    form.submit()
    form.remove()
  }
}

const SINK_NAME_PREFIX = 'dh-download-sink-'
// Longer than any proxy in front of the backend waits for a response (nginx
// proxy_read_timeout is 1 h for downloads).
const SINK_MAX_AGE_MS = 2 * 60 * 60 * 1000
const GENERIC_REASON = 'the server did not accept the download request'

let sinkCount = 0

/**
 * Creates the hidden iframe that serves as the navigation target of one
 * download request. Navigating an iframe (instead of the top-level page) means
 * a server error response cannot blow away the SPA — a successful response is
 * turned into a download by its Content-Disposition: attachment header.
 *
 * Every request gets its own frame: navigating a frame again cancels a request
 * that still waits for its response headers. Removing the frame does the same,
 * and nothing signals that a download has started, so a frame is removed only
 * once it has shown an error or is too old to be waiting.
 */
function createSinkFrame(onError) {
  removeStaleSinkFrames()
  const frame = document.createElement('iframe')
  frame.name = `${SINK_NAME_PREFIX}${++sinkCount}`
  frame.hidden = true
  frame.dataset.createdAt = String(Date.now())
  frame.addEventListener('load', () => {
    const doc = getFrameDocument(frame)
    // The empty document every new frame starts with; it stays in place when
    // the response becomes a download.
    if (doc?.URL === 'about:blank') return
    const reason = readErrorReason(doc)
    frame.remove()
    onError(reason)
  })
  document.body.appendChild(frame)
  return frame
}

function removeStaleSinkFrames() {
  const oldest = Date.now() - SINK_MAX_AGE_MS
  for (const frame of document.querySelectorAll(`iframe[name^="${SINK_NAME_PREFIX}"]`)) {
    if (Number(frame.dataset.createdAt) < oldest) frame.remove()
  }
}

/** The frame's document, or null for e.g. the browser's own network error page. */
function getFrameDocument(frame) {
  try {
    return frame.contentDocument
  } catch {
    return null
  }
}

/** The backend's reason from its JSON error body, else a generic one. */
function readErrorReason(doc) {
  try {
    const { error, message } = JSON.parse(doc.body.textContent)
    return error || message || GENERIC_REASON
  } catch {
    // Not from the backend, e.g. a proxy's HTML error page.
    return GENERIC_REASON
  }
}

export default DownloadService
