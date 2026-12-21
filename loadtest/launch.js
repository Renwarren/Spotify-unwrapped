// A launch-day load: a sharp ramp to the peak rate, a hold, then the long tail.
// Every request is a different random user, so the cache cannot be warmed by
// one user's repeats; what matters is whether the data is already in memory.
//
//   docker run --rm -v ./loadtest:/scripts -v ./data/loadtest:/data \
//     -e RATE=1500 grafana/k6 run --summary-export /data/summary.json /scripts/launch.js
import http from 'k6/http';
import { check } from 'k6';
import { SharedArray } from 'k6/data';

const ids = new SharedArray('ids', () => JSON.parse(open('/data/ids.json')));
const target = __ENV.TARGET || 'http://host.docker.internal:8080';
const peak = Number(__ENV.RATE || 1500);

export const options = {
  scenarios: {
    launch: {
      executor: 'ramping-arrival-rate',
      startRate: 50,
      timeUnit: '1s',
      preAllocatedVUs: 300,
      maxVUs: 2000,
      stages: [
        { target: peak, duration: '8s' },
        { target: peak, duration: '30s' },
        { target: Math.round(peak / 5), duration: '12s' },
      ],
    },
  },
  thresholds: {
    'http_req_failed': ['rate<0.01'],
    'http_req_duration{name:wrapped}': ['p(99)<500'],
  },
  summaryTrendStats: ['avg', 'med', 'p(90)', 'p(95)', 'p(99)', 'max'],
};

export default function () {
  // About one request in ten is a screen loading the global counter.
  if (Math.random() < 0.1) {
    const res = http.get(`${target}/opened`, { tags: { name: 'opened' } });
    check(res, { 'counter ok': (r) => r.status === 200 });
    return;
  }
  const id = ids[Math.floor(Math.random() * ids.length)];
  const res = http.get(`${target}/wrapped/${id}`, { tags: { name: 'wrapped' } });
  check(res, { 'report ok': (r) => r.status === 200 });
}
