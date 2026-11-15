import { HttpErrorResponse, HttpInterceptorFn, HttpResponse } from '@angular/common/http';
import { inject } from '@angular/core';
import { catchError, tap, throwError } from 'rxjs';
import { AuthStateService } from '../services/auth-state.service';
import { PwaService } from '../services/pwa.service';

export const versionInterceptor: HttpInterceptorFn = (req, next) => {
  const pwa = inject(PwaService);
  const authState = inject(AuthStateService);

  const isApiRequest = req.url.startsWith('/api/');
  const isLogoutRequest = req.url.endsWith('/api/v1/auth/logout');

  let cloned = req;
  if (isApiRequest) {
    // Attach X-Requested-With on same-origin API requests so Google Cloud IAP returns 401
    // instead of an opaque cross-origin 302 redirect when session cookies expire.
    const headers: Record<string, string> = {
      'X-Requested-With': 'XMLHttpRequest'
    };
    const devOverride = authState.getDevEmailOverride();
    if (devOverride && !isLogoutRequest) {
      headers['X-Dev-User-Email'] = devOverride;
    }
    cloned = req.clone({ setHeaders: headers });
  }

  return next(cloned).pipe(
    tap((event) => {
      if (event instanceof HttpResponse) {
        const ver = event.headers.get('X-Jynko-Version');
        const buildId = event.headers.get('X-Jynko-Build-Id');
        if (ver && buildId) {
          pwa.observeServerHeaders(ver, buildId);
        }
      }
    }),
    catchError((err: unknown) => {
      if (
        isApiRequest &&
        !isLogoutRequest &&
        err instanceof HttpErrorResponse &&
        err.status === 401
      ) {
        authState.markSessionExpired();
      }
      return throwError(() => err);
    })
  );
};
