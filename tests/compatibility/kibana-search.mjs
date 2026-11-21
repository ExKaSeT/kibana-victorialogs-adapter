import { inflateSync } from 'node:zlib';

export async function describeBatchedSearch(response) {
  if (!response) return null;
  const request = response.request();
  const url = new URL(request.url());
  const search = { path: url.pathname + url.search, request: request.postDataJSON(), status: response.status() };
  try {
    const lines = (await response.text()).trim().split('\n');
    search.responses = lines.map((line) => {
      const json = url.searchParams.get('compress') === 'true'
        ? inflateSync(Buffer.from(line, 'base64')).toString('utf8')
        : line;
      const { result, error } = JSON.parse(json);
      return {
        hits: result?.rawResponse?.hits,
        aggregations: result?.rawResponse?.aggregations,
        requestParams: result?.requestParams,
        error,
      };
    });
  } catch (error) {
    search.readError = error.message;
  }
  return search;
}
