const fs = require('node:fs');
const path = require('node:path');
const { reportFreeBytes } = require('./storage.cjs');

const runnerTemp = fs.realpathSync(process.env.RUNNER_TEMP);
const scratch = fs.mkdtempSync(path.join(runnerTemp, 'dockpipe-job-'));
fs.appendFileSync(process.env.GITHUB_STATE, `scratch=${scratch}\n`);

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
