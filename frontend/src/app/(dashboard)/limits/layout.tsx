import { ScopeGuard } from '../_components';

export default function LimitsLayout({ children }: { children: React.ReactNode }) {
  return <ScopeGuard scope="platform:limits:read">{children}</ScopeGuard>;
}
