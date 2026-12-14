const fs = require('node:fs');
const path = require('node:path');
const { reportFreeBytes } = require('./storage.cjs');

const cleanupFailure = process.env['INPUT_CLEANUP-FAILURE'] || 'error';
if (cleanupFailure !== 'error' && cleanupFailure !== 'warn')
  throw new Error('cleanup-failure must be error or warn');

const runnerTemp = fs.realpathSync(process.env.RUNNER_TEMP);
// An existing directory is never adopted or registered for cleanup.
const stableBuildPath = process.env['INPUT_STABLE-BUILD-PATH'] === 'true';
let scratch;
if (stableBuildPath) {
  scratch = path.join(runnerTemp, 'dockpipe-job-stable');
  fs.mkdirSync(scratch, { mode: 0o700 });
} else {
  scratch = fs.mkdtempSync(path.join(runnerTemp, 'dockpipe-job-'));
}

fs.appendFileSync(process.env.GITHUB_STATE, `scratch=${scratch}\ncleanup_failure=${cleanupFailure}\n`);

const temporary = path.join(scratch, 'tmp');
fs.mkdirSync(temporary);
const variables = {
  DOCKPIPE_CI_SCRATCH: scratch,
  TMPDIR: temporary,
  TMP: temporary,
  TEMP: temporary,
  GOTMPDIR: temporary,
};

const environment = Object.entries(variables)
  .map(([key, value]) => `${key}=${value.split(path.sep).join('/')}\n`)
  .join('');
fs.appendFileSync(process.env.GITHUB_ENV, environment);

reportFreeBytes(runnerTemp, 'before downloads');
