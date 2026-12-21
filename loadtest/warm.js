// Reads every published report once, so the store's cache is full before the
// load arrives. This is the "capacity set up ahead of time" step.
import http from 'k6/http';
import { SharedArray } from 'k6/data';

const ids = new SharedArray('ids', () => JSON.parse(open('/data/ids.json')));
const target = __ENV.TARGET || 'http://host.docker.internal:8080';

export const options = {
  scenarios: { warm: { executor: 'shared-iterations', vus: 32, iterations: ids.length, maxDuration: '5m' } },
};

export default function () {
  http.get(`${target}/wrapped/${ids[__ITER]}`);
}
