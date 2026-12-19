/**
 * Test-only stand-in for skills-service and for the identity preferences the Favourites view reads,
 * reached by Next.js server fetches that page.route cannot see.
 */
import { createServer } from 'node:http';
import { BROKEN, MARKETPLACES, SKILLS, UNAVAILABLE_MESSAGE } from './skills-fixtures.ts';

const port = Number(process.env.PLAYWRIGHT_SKILLS_PORT ?? '3101');
const unavailable = { code: 'marketplace_unavailable', message: UNAVAILABLE_MESSAGE };
// One preferences document per session token, as identity keeps one per user.
const preferences = new Map();
const bundlesBySession = new Map();

createServer((req, res) => {
  const url = new URL(req.url, 'http://localhost');
  const json = (status, body) => {
    res.writeHead(status, { 'Content-Type': 'application/json' });
    res.end(JSON.stringify(body));
  };

  if (url.pathname === '/health') return json(200, {});
  if (!req.headers.authorization?.startsWith('Bearer ')) return json(401, { code: 'unauthorized' });
  // Server-side requests from the settings navigation tests.
  if (url.pathname === '/policy/grants') {
    const offset = Number(url.searchParams.get('offset'));
    const limit = Number(url.searchParams.get('limit'));
    const total = 501;
    const grants = Array.from({ length: Math.min(limit, total - offset) }, (_, i) => ({
      id: 'grant-' + (offset + i + 1),
      principal_type: 'HUMAN',
      principal_id: 'person-' + (offset + i + 1),
      scopes: ['agents:read'],
      tenant_id: 'test-tenant',
      created_at: '2026-11-01T00:00:00Z',
    }));
    return json(200, { grants, total, offset, limit });
  }
  if (url.pathname === '/policy/tenant-budget') return json(200, { tenant_id: 'test-tenant' });
  if (url.pathname === '/budgets/principals') return json(200, { period: '2026-12', data: [] });

  if (url.pathname === '/policy/roles')
    return json(200, {
      roles: [
        {
          id: 'r1',
          tenant_id: 'test-tenant',
          role: 'release-engineer',
          scopes: ['agents:read'],
          budget: { limit_usd: 300, reset_cadence: 'monthly' },
          created_at: '2026-10-01T00:00:00Z',
        },
      ],
    });
  if (
    url.pathname === '/policy/effective-scopes' &&
    req.headers.authorization === 'Bearer key-dependencies'
  ) {
    const metadata = 'connection:github:metadata:read';
    const issues = 'connection:github:issues:read';
    return json(200, {
      scopes: [issues, metadata],
      entries: [{ scope: issues, requires: [metadata] }, { scope: metadata }],
    });
  }
  if (url.pathname === '/policy/effective-scopes')
    return json(200, {
      scopes: ['skills:read'],
      entries: [
        {
          scope: 'skills:read',
          resource_type: 'skills',
          path: [],
          action: 'read',
          description: 'List available skills',
        },
      ],
    });
  if (url.pathname === '/identity/tokens') return json(200, { tokens: [] });
  if (url.pathname === '/policy/vocabulary') return json(200, { scopes: [] });
  if (url.pathname === '/policy/scopes/explain')
    return json(200, {
      principal_type: 'HUMAN',
      principal_id: 'user-e2e',
      tenant_id: 'test-tenant',
      from_roles: [],
      from_grants: [],
      effective_scopes: [],
    });
  if (url.pathname === '/identity/preferences') {
    const user = req.headers.authorization;
    if (req.method !== 'PUT') return json(200, preferences.get(user) ?? {});
    let body = '';
    req.on('data', (chunk) => (body += chunk));
    req.on('end', () => {
      preferences.set(user, JSON.parse(body || '{}'));
      json(200, {});
    });
    return;
  }
  if (!url.pathname.startsWith('/v1/')) return json(404, { code: 'not_found' });
  if (url.pathname === '/v1/marketplaces') return json(200, { marketplaces: MARKETPLACES });
  // Keep writes isolated between parallel browser tests and across RSC reloads.
  if (url.pathname === '/v1/bundles' || url.pathname.startsWith('/v1/bundles/')) {
    const session = req.headers.authorization;
    const bundles = bundlesBySession.get(session) ?? new Map();
    if (url.pathname !== '/v1/bundles') {
      const saved = bundles.get(url.pathname.slice('/v1/bundles/'.length));
      return saved
        ? json(200, saved)
        : json(404, { code: 'not_found', message: 'Bundle not found.' });
    }
    if (req.method === 'GET') return json(200, { bundles: [...bundles.values()] });
    if (req.method !== 'POST') return json(405, {});
    let body = '';
    req.on('data', (chunk) => (body += chunk));
    req.on('end', () => {
      const { slug, name, description, skills } = JSON.parse(body);
      const entries = skills.map(({ marketplace, path }) =>
        SKILLS.find(({ summary }) => summary.marketplace === marketplace && summary.path === path),
      );
      if (!entries.length || entries.includes(undefined))
        return json(400, { code: 'invalid_request' });
      const now = new Date().toISOString();
      const bundle = {
        id: slug,
        slug,
        name,
        description,
        source: 'api',
        createdAt: now,
        updatedAt: now,
        skills: entries.map(({ summary, detail }) => ({
          marketplace: summary.marketplace,
          path: summary.path,
          skill: summary,
          repository: detail.repository,
          ref: detail.ref,
          commit: detail.commit,
        })),
      };
      bundles.set(slug, bundle);
      bundlesBySession.set(session, bundles);
      json(201, bundle);
    });
    return;
  }

  if (url.pathname === '/v1/marketplaces/skills') {
    const slug = url.searchParams.get('marketplace') ?? '';
    const keys = url.searchParams.getAll('keys');
    const search = (url.searchParams.get('search') ?? '').toLowerCase();
    const offset = Number(url.searchParams.get('offset') ?? '0');
    const limit = Number(url.searchParams.get('limit') ?? '10');
    if (slug === BROKEN.slug) return json(502, unavailable);
    const matched = SKILLS.map((entry) => entry.summary)
      .filter(
        (s) =>
          (!slug || s.marketplace === slug) &&
          (keys.length === 0 || keys.includes(`${s.marketplace}:${s.path}`)) &&
          (!search || `${s.title} ${s.name} ${s.description}`.toLowerCase().includes(search)),
      )
      .sort((a, b) => a.title.localeCompare(b.title, 'en', { sensitivity: 'base' }));
    const everyMarketplace = !slug && keys.length === 0;
    return json(200, {
      skills: matched.slice(offset, offset + limit),
      total: matched.length,
      offset,
      limit,
      ...(everyMarketplace && {
        failures: [{ marketplace: BROKEN.slug, message: UNAVAILABLE_MESSAGE }],
      }),
    });
  }

  const [, , slug, , ...path] = url.pathname.split('/').filter(Boolean).map(decodeURIComponent);
  if (slug === BROKEN.slug) return json(502, unavailable);
  const found = SKILLS.find(
    (entry) => entry.detail.marketplace === slug && entry.detail.path === path.join('/'),
  );
  if (!found) return json(404, { code: 'not_found', message: 'Skill not found.' });
  const file = url.searchParams.get('file');
  if (file === null) return json(200, found.detail);
  return file in found.bodies
    ? json(200, { path: file, content: found.bodies[file] })
    : json(404, { code: 'not_found', message: 'File not found.' });
}).listen(port, '127.0.0.1');
