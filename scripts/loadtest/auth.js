import http from 'k6/http';
import { sleep } from 'k6';
import { Counter, Rate, Trend } from 'k6/metrics';

export const API_URL = (__ENV.API_URL || 'http://127.0.0.1:8080').replace(/\/+$/, '');
export const PVMBG_URL = (__ENV.PVMBG_URL || 'http://127.0.0.1:8082').replace(/\/+$/, '');
export const HTTP_TIMEOUT = __ENV.K6_HTTP_TIMEOUT || '5s';
// Tokens come from token_broker.py, which logs in once per client. Every virtual user
// logging in itself would exceed the Auth Service limit of 20 requests per second.
export const TOKEN_BROKER_URL = (__ENV.TOKEN_BROKER_URL || 'http://127.0.0.1:8099').replace(/\/+$/, '');
const BROKER_ATTEMPTS = 3;
// The broker renews halfway through a token's lifetime. Each user asks again at a random
// moment in the first half of the remaining time, so 10000 users do not ask at once.
const RENEW_SPREAD_SHARE = 0.5;

export const controlled429 = new Counter('controlled_429');
export const systemErrorRate = new Rate('system_error_rate');
export const businessLatency = new Trend('business_latency', true);
export const authErrorRate = new Rate('auth_error_rate');
export const businessRequests = new Counter('business_requests');
export const successfulRequests = new Counter('successful_requests');
export const expiredAccessRetries = new Counter('expired_access_retries');

function brokerParams(stale) {
  return {
    headers: stale ? { 'X-Stale-Token': stale } : {},
    // The token is in the body, also when a scenario discards response bodies.
    responseType: 'text',
    timeout: HTTP_TIMEOUT,
    tags: { name: 'token_broker', kind: 'auth' },
  };
}

export class TokenSession {
  constructor(clientID) {
    this.clientID = clientID || __ENV.CLIENT_ID || 'field-team';
    this.accessToken = '';
    this.refreshAt = 0;
  }

  token() {
    if (this.accessToken && Date.now() < this.refreshAt) {
      return this.accessToken;
    }
    return this.fetch('');
  }

  // Reports the rejected token, so the broker renews once however many users saw the 401.
  renew() {
    return this.fetch(this.accessToken);
  }

  fetch(stale) {
    const url = `${TOKEN_BROKER_URL}/token/${encodeURIComponent(this.clientID)}`;
    let response;
    for (let attempt = 0; attempt < BROKER_ATTEMPTS; attempt += 1) {
      response = http.get(url, brokerParams(stale));
      if (response.status === 200) {
        break;
      }
      sleep(1);
    }
    authErrorRate.add(response.status !== 200, { kind: 'auth' });
    if (response.status !== 200) {
      throw new Error(`token broker answered ${response.status} for ${this.clientID}`);
    }
    const body = response.json();
    this.accessToken = body.access_token;
    const spread = (body.expires_at - body.refresh_at) * RENEW_SPREAD_SHARE;
    this.refreshAt = body.refresh_at + Math.random() * spread;
    return this.accessToken;
  }

  request(method, path, params = {}) {
    let token = this.token();
    const correlationID = `field-k6-${__VU}-${__ITER}-${Date.now()}`;
    let response;
    for (let attempt = 0; attempt < 2; attempt += 1) {
      const headers = Object.assign({}, params.headers || {}, {
        Accept: 'application/json',
        Authorization: `Bearer ${token}`,
        'X-Correlation-ID': correlationID,
      });
      const requestParams = Object.assign({}, params, {
        headers,
        timeout: params.timeout || HTTP_TIMEOUT,
        tags: Object.assign({}, params.tags || {}, { kind: 'business' }),
      });
      response = http.request(method, `${API_URL}${path}`, null, requestParams);
      if (response.status !== 401 || attempt === 1) {
        return response;
      }
      expiredAccessRetries.add(1);
      token = this.renew();
    }
    return response;
  }
}

export function observe(response, tags = {}, expectedStatuses = [200]) {
  const status = response.status;
  const labels = Object.assign({}, tags);
  controlled429.add(status === 429 ? 1 : 0, labels);
  businessRequests.add(1, labels);
  // Exclude controlled rejection from BOTH numerator and denominator.
  if (status !== 429) systemErrorRate.add(expectedStatuses.indexOf(status) === -1, labels);
  successfulRequests.add(status === 200 ? 1 : 0, labels);
  // Fast rejection must not make the successful-request p95 look better.
  if (status === 200) businessLatency.add(response.timings.duration, labels);
}

export function sourceStatus(body, source) {
  if (!body || !Array.isArray(body.sources)) {
    return null;
  }
  for (const item of body.sources) {
    if (item.source === source) {
      return item;
    }
  }
  return null;
}

export function requestOutage(enabled, mode = 'error') {
  // The cluster runs the mocks with ADMIN_KEY_REQUIRED=false, so the key is optional.
  const adminKey = __ENV.PVMBG_ADMIN_KEY || '';
  const headers = { 'Content-Type': 'application/json' };
  if (adminKey) {
    headers['X-Admin-Key'] = adminKey;
  }
  const response = http.post(
    `${PVMBG_URL}/admin/outage`,
    JSON.stringify({ enabled, mode }),
    {
      headers,
      timeout: HTTP_TIMEOUT,
      tags: { name: 'pvmbg_admin_outage', kind: 'control' },
    },
  );
  if (response.status !== 200) {
    throw new Error(`PVMBG outage control failed with status ${response.status}`);
  }
  return response;
}
