const fs = require('node:fs');

function reportFreeBytes(directory, phase) {
  const identity = `run ${process.env.GITHUB_RUN_ID} attempt ${process.env.GITHUB_RUN_ATTEMPT} job ${process.env.GITHUB_JOB}`;
  try {
    const { bavail, bsize } = fs.statfsSync(directory, { bigint: true });
    const entry = `Scratch disk (${identity}, ${phase}): ${bavail * bsize} free bytes`;
    console.log(entry);

    if (process.env.GITHUB_STEP_SUMMARY)
      fs.appendFileSync(process.env.GITHUB_STEP_SUMMARY, `- ${entry}\n`);
  } catch (error) {
    console.warn(`Scratch disk measurement unavailable (${identity}, ${phase}): ${error.code || error.message}`);
  }
}

if (require.main === module)
  reportFreeBytes(process.env.RUNNER_TEMP, 'after build or download');

module.exports = { reportFreeBytes };
