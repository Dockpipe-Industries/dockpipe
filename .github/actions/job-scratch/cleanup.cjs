const fs = require('node:fs');
const path = require('node:path');
const { reportFreeBytes } = require('./storage.cjs');

const scratch = process.env.STATE_scratch;
if (scratch) {
  const runnerTemp = fs.realpathSync(process.env.RUNNER_TEMP);
  if (path.dirname(scratch) !== runnerTemp || !/^dockpipe-job-[a-zA-Z0-9]{6}$/.test(path.basename(scratch))) {
    throw new Error('Refusing to remove a path outside this job scratch allocation');
  }

  reportFreeBytes(runnerTemp, 'before cleanup');
  fs.rmSync(scratch, { recursive: true, force: true, maxRetries: 3 });
  reportFreeBytes(runnerTemp, 'after cleanup');
}
