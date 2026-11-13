import { HttpInterceptorFn, HttpResponse } from '@angular/common/http';
import { inject } from '@angular/core';
import { tap } from 'rxjs';
import { PwaService } from '../services/pwa.service';

export const versionInterceptor: HttpInterceptorFn = (req, next) => {
  const pwa = inject(PwaService);

  // Attach X-Requested-With on same-origin API requests so Google Cloud IAP returns 401
  // instead of an opaque cross-origin 302 redirect when session cookies expire.
  const cloned = req.url.startsWith('/api/')
    ? req.clone({ setHeaders: { 'X-Requested-With': 'XMLHttpRequest' } })
    : req;

  return next(cloned).pipe(
    tap((event) => {
      if (event instanceof HttpResponse) {
        const ver = event.headers.get('X-Jynko-Version');
        const buildId = event.headers.get('X-Jynko-Build-Id');
        if (ver && buildId) {
          pwa.observeServerHeaders(ver, buildId);
        }
      }
    })
  );
};
