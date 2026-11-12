import { check } from 'k6';
import { TokenSession, observe } from './auth.js';

// P2.7 compares how many reads per second one and three Aggregators answer. Every user
// sends its next request as soon as the last one returns, so the Aggregator, not the
// users, sets the pace. Keep VUS below the Client API slots (MAX_CONCURRENT per
// instance), or the count measures admission instead of the Aggregator.
const vus = Number(__ENV.VUS || 150);
const duration = __ENV.DURATION || '60s';
const session = new TokenSession();

export const options = {
  summaryTrendStats: ['avg', 'min', 'med', 'max', 'p(90)', 'p(95)', 'p(99)'],
  discardResponseBodies: true,
  scenarios: {
    throughput: {
      executor: 'constant-vus',
      vus,
      duration,
      tags: { scenario: 'throughput' },
    },
  },
  thresholds: {
    system_error_rate: ['rate<0.01'],
    auth_error_rate: ['rate<0.01'],
    successful_requests: ['count>0'],
  },
};

export default function () {
  const response = session.request('GET', '/v1/hazards/seismic?limit=20', { tags: { endpoint: 'seismic' } });
  observe(response, { endpoint: 'seismic' }, [200]);
  check(response, { 'throughput request returns data': (result) => result.status === 200 });
}
