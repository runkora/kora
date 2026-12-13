import 'server-only';
import { NextResponse } from 'next/server';
import type { BundleSkillRef, UpdateBundleRequest } from '@runkora/shared/api';

const validRefs = (value: unknown): value is BundleSkillRef[] =>
  Array.isArray(value) &&
  value.every((ref) => typeof ref?.marketplace === 'string' && typeof ref.path === 'string');

export async function readBundleBody(
  req: Request,
): Promise<(UpdateBundleRequest & { slug?: string }) | null> {
  const body = await req.json().catch(() => null);
  if (!body || typeof body !== 'object' || Array.isArray(body)) return null;
  for (const field of ['slug', 'name', 'description']) {
    if (field in body && typeof body[field] !== 'string') return null;
  }
  for (const field of ['skills', 'add_skills', 'remove_skills']) {
    if (field in body && !validRefs(body[field])) return null;
  }
  return body;
}

export const invalidBody = () =>
  NextResponse.json(
    { code: 'invalid_request', message: 'Invalid bundle request.' },
    { status: 400 },
  );
