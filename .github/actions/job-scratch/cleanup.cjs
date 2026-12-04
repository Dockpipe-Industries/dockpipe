const fs = require('node:fs');
const path = require('node:path');
const { reportFreeBytes } = require('./storage.cjs');

function removeScratch(scratch) {
  const runnerTemp = fs.realpathSync(process.env.RUNNER_TEMP);
  if (path.dirname(scratch) !== runnerTemp || !/^dockpipe-job-[a-zA-Z0-9]{6}$/.test(path.basename(scratch))) {
    throw new Error('Refusing to remove a path outside this job scratch allocation');
  }

  reportFreeBytes(runnerTemp, 'before cleanup');
  fs.rmSync(scratch, { recursive: true, force: true, maxRetries: 3 });
  reportFreeBytes(runnerTemp, 'after cleanup');
}

const scratch = process.env.STATE_scratch;
if (scratch) {
  try {
    removeScratch(scratch);
  } catch (error) {
    if (process.env.STATE_cleanup_failure !== 'warn')
      throw error;

    console.log(`::warning title=Job scratch cleanup failed::Scratch removal failed (${error.code || error.message}). Review the publication steps before retrying this job.`);
  }
}
