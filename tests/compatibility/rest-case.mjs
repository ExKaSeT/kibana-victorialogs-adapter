import assert from 'node:assert/strict';

export async function compareREST({
  setupBaseline, setupCandidate, runBaseline, runCandidate, expectations, requests,
}) {
  let baseline;
  async function check(phase, setup, run) {
    try {
      await setup();
    } catch (error) {
      error.details = { ...error.details, phase, kind: 'setup', baseline, requests };
      throw error;
    }

    let actual;
    try {
      actual = await run();
      assert.deepEqual(actual, expectations);
    } catch (error) {
      error.details = {
        ...error.details,
        phase,
        kind: 'assertion',
        baseline,
        requests,
        expected: expectations,
        actual,
        diff: error.message,
      };
      throw error;
    }
    return actual;
  }

  baseline = await check('baseline', setupBaseline, runBaseline);
  const candidate = await check('candidate', setupCandidate, runCandidate);
  return { baseline, candidate, requests };
}
