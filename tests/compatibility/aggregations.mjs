import { bucketCases } from './aggregation-buckets.mjs';
import { metricCases } from './aggregation-metrics.mjs';

export const aggregationCases = { ...bucketCases, ...metricCases };
