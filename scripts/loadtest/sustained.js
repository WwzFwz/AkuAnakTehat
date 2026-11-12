import { check, sleep } from 'k6';
import { TokenSession, observe } from './auth.js';

// P2.6 asks for at least 10000 virtual users held for at least 120 seconds. Users are
// added over RAMP first, so the token broker and Client API are not hit by 10000 new
// connections in the same second; only the hold counts as the sustained period.
const vus = Number(__ENV.VUS || 10000);
const ramp = __ENV.RAMP || '60s';
const duration = __ENV.DURATION || '120s';
const pause = Number(__ENV.SLEEP || 1);
const session = new TokenSession();

export const options = {
  summaryTrendStats: ['avg', 'min', 'med', 'max', 'p(90)', 'p(95)', 'p(99)'],
  // Only status and timings are read, and 10000 users keeping bodies cost memory on the k6 machine.
  discardResponseBodies: true,
  scenarios: {
    sustained: {
      executor: 'ramping-vus',
      startVUs: 0,
      stages: [
        { duration: ramp, target: vus },
        { duration, target: vus },
      ],
      gracefulRampDown: '10s',
      tags: { scenario: 'sustained' },
    },
  },
  thresholds: {
    system_error_rate: ['rate<0.01'],
    auth_error_rate: ['rate<0.01'],
    successful_requests: ['count>0'],
    'controlled_429': ['count>=0'],
  },
};

export default function () {
  const type = __VU % 2 === 0 ? 'VOLCANIC' : 'SEISMIC';
  const endpoint = type === 'VOLCANIC' ? 'volcanic' : 'seismic';
  const response = session.request('GET', `/v1/hazards/${endpoint}?limit=20`, {
    tags: { endpoint },
  });
  observe(response, { endpoint }, [200]);
  check(response, {
    'sustained request returns data or controlled rejection': (result) => result.status === 200 || result.status === 429,
  });
  sleep(pause);
}
