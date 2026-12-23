// Example Next.js proxy.ts integration for routing /ddi-xlsx/** on the
// dashboard domain to the internal Kubernetes ddi-xlsx-server Service.
//
// - /ddi-xlsx/** (docs & WASM playground): public, no login required
// - /ddi-xlsx/api/config: passes session user when logged in so the UI can show
//   either the upload workspace or a login prompt
// - /ddi-xlsx/api/transfers/**: requires a valid dashboard session; injects
//   X-Internal-Proxy-Secret and X-Walla-User-Email before rewriting
import { NextRequest, NextResponse } from 'next/server';

const DDI_XLSX_BASE_PATH = '/ddi-xlsx';
const DDI_XLSX_UPSTREAM = process.env.DDI_XLSX_INTERNAL_URL || 'http://ddi-xlsx-server:8080';
const DDI_XLSX_PROXY_SECRET = process.env.DDI_XLSX_PROXY_SECRET || '';

// Replace with your dashboard's real session resolver (cookie/JWT/Better Auth).
async function resolveDashboardUser(req: NextRequest): Promise<{ email: string; id: string } | null> {
  // Example: const session = await getSessionFromRequest(req);
  void req;
  return null;
}

export async function handleDdiXlsxProxy(req: NextRequest): Promise<NextResponse | null> {
  const { pathname, search } = req.nextUrl;
  if (pathname !== DDI_XLSX_BASE_PATH && !pathname.startsWith(`${DDI_XLSX_BASE_PATH}/`)) {
    return null;
  }

  const isApi = pathname.startsWith(`${DDI_XLSX_BASE_PATH}/api/`);
  const isConfigApi = pathname === `${DDI_XLSX_BASE_PATH}/api/config`;

  const headers = new Headers(req.headers);
  // Strip any client-spoofed internal auth headers before forwarding.
  headers.delete('x-internal-proxy-secret');
  headers.delete('x-walla-user-email');
  headers.delete('x-walla-user-id');
  headers.delete('x-forwarded-user');

  if (isApi) {
    const user = await resolveDashboardUser(req);
    if (!user && !isConfigApi) {
      return NextResponse.json(
        { error: '대시보드 로그인 후 이용할 수 있습니다.' },
        { status: 401 },
      );
    }
    if (DDI_XLSX_PROXY_SECRET) {
      headers.set('x-internal-proxy-secret', DDI_XLSX_PROXY_SECRET);
    }
    if (user) {
      headers.set('x-walla-user-email', user.email);
      headers.set('x-walla-user-id', user.id);
    }
  }

  const upstreamURL = new URL(`${pathname}${search}`, DDI_XLSX_UPSTREAM);
  return NextResponse.rewrite(upstreamURL, {
    request: { headers },
  });
}
