import assert from 'node:assert/strict';

export async function compareREST({
  setupBaseline, setupCandidate, runBaseline, runCandidate, expectations, candidateExpectations = expectations, requests,
}) {
  let baseline;
  async function check(phase, setup, run, expected) {
    try {
      await setup();
    } catch (error) {
      error.details = { ...error.details, phase, kind: 'setup', baseline, requests };
      throw error;
    }

    let actual;
    try {
      actual = await run();
      assert.deepEqual(actual, expected);
    } catch (error) {
      error.details = {
        ...error.details,
        phase,
        kind: 'assertion',
        baseline,
        requests,
        expected,
        actual,
        diff: error.message,
      };
      throw error;
    }
    return actual;
  }

  baseline = await check('baseline', setupBaseline, runBaseline, expectations);
  const candidate = await check('candidate', setupCandidate, runCandidate, candidateExpectations);
  return { baseline, candidate, requests };
}

export const unsupportedLogPage = { status: 400, error: 'unsupported_feature' };

export function observeUnsupportedLogPage(response, reason) {
  assert.equal(response.status, unsupportedLogPage.status, response.text);
  const { error } = JSON.parse(response.text);
  assert.equal(error?.type, unsupportedLogPage.error, response.text);
  assert.match(error?.reason, reason);
  return { status: response.status, error: error.type };
}
