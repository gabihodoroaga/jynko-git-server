import { Component, ElementRef, OnInit, ViewChild, inject, signal } from '@angular/core';
import { RouterLink, RouterLinkActive, RouterOutlet } from '@angular/router';
import { ApiService } from './core/services/api.service';
import { PwaService } from './core/services/pwa.service';
import { UserMe } from './core/models/api.models';

@Component({
  selector: 'app-root',
  standalone: true,
  imports: [RouterOutlet, RouterLink, RouterLinkActive],
  template: `
    <!-- Persistent polite live region for screen-reader version/status announcements -->
    <div class="sr-only" aria-live="polite" aria-atomic="true">
      {{ pwa.liveAnnouncement() }}
    </div>

    <!-- Top Inline Update Notification Banner -->
    @if (pwa.updateAvailable()) {
      <div role="region" aria-label="Application update notification"
           class="bg-sky-50 border-b border-sky-200 px-3 sm:px-4 py-2 text-xs text-sky-950">
        <div class="max-w-7xl mx-auto flex flex-wrap items-center justify-between gap-2.5">
          <div class="flex items-center space-x-2 min-w-0">
            <span class="inline-flex h-2 w-2 rounded-full bg-sky-600 shrink-0" aria-hidden="true"></span>
            @if (pwa.serverUpdateAvailable() && pwa.latestVersion(); as latest) {
              <span class="font-medium">
                New version <strong class="font-semibold font-mono">v{{ latest.version }}</strong>
                @if (latest.commit && latest.commit !== 'dev') {
                  <span class="text-sky-800 font-mono">({{ latest.commit }})</span>
                }
                is available
                @if (pwa.currentVersion(); as cur) {
                  <span class="text-sky-700 hidden sm:inline">(running v{{ cur.version }})</span>
                }.
              </span>
            } @else {
              <span class="font-medium">An updated version of jynko Git Server is ready.</span>
            }
          </div>
          <div class="flex items-center space-x-2 shrink-0">
            <button type="button"
                    (click)="pwa.applyUpdate()"
                    [disabled]="pwa.reloading()"
                    class="min-h-6 px-3 py-1 bg-sky-600 hover:bg-sky-500 disabled:opacity-60 text-white font-semibold rounded-md shadow-xs transition cursor-pointer">
              {{ pwa.reloading() ? 'Reloading…' : 'Reload' }}
            </button>
            <button type="button"
                    (click)="pwa.dismissUpdate()"
                    aria-label="Dismiss update notification"
                    class="min-h-6 px-2.5 py-1 text-sky-800 hover:text-sky-950 hover:bg-sky-100 font-medium rounded-md transition cursor-pointer">
              Later
            </button>
          </div>
        </div>
      </div>
    }

    @if (pwa.isOffline()) {
      <div role="status"
           class="bg-amber-50 border-b border-amber-200 px-4 py-1.5 text-xs text-amber-900 flex items-center justify-center space-x-2">
        <svg aria-hidden="true" class="w-4 h-4 text-amber-600 shrink-0" fill="none" stroke="currentColor" viewBox="0 0 24 24">
          <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2"
                d="M18.364 5.636a9 9 0 010 12.728m0 0l-2.829-2.829m2.829 2.829L21 21M15.536 8.464a5 5 0 010 7.072m0 0l-2.829-2.829m-4.243 4.243a9 9 0 01-2.828-6.364m0 0L3 3m2.636-2.636a5 5 0 017.072 0"></path>
        </svg>
        <span class="font-medium text-center">You are offline. Cached shell and local assets are active.</span>
      </div>
    }

    <!-- Sticky Mobile & Desktop Responsive Header -->
    <header class="border-b border-slate-200 bg-white sticky top-0 z-30 shadow-xs pt-[env(safe-area-inset-top)]">
      <div class="max-w-7xl mx-auto px-3 sm:px-6 lg:px-8 h-14 flex items-center justify-between gap-3">
        <!-- Logo, Title & Version Badge -->
        <div class="flex items-center space-x-2.5 sm:space-x-4 min-w-0">
          <a routerLink="/" (click)="mobileMenuOpen.set(false)" class="flex items-center space-x-2 text-slate-900 font-semibold text-base tracking-tight hover:text-sky-600 transition shrink-0">
            <span class="inline-flex items-center justify-center w-8 h-8 rounded-lg bg-sky-50 border border-sky-200 text-sky-600 shrink-0">
              <svg aria-hidden="true" class="w-5 h-5" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2"
                  d="M8 9l3 3-3 3m5 0h3M5 20h14a2 2 0 002-2V6a2 2 0 00-2-2H5a2 2 0 00-2 2v12a2 2 0 002 2z"></path>
              </svg>
            </span>
            <span class="hidden sm:inline">jynko Git Server</span>
            <span class="sm:hidden font-bold">jynko</span>
          </a>

          @if (pwa.currentVersion(); as ver) {
            <button type="button"
                    (click)="openPwaModal()"
                    [attr.aria-label]="pwa.hasPendingUpdate() ? 'v' + ver.version + ' — Update available, view version details' : 'v' + ver.version + ' — View version and app details'"
                    class="inline-flex items-center space-x-1.5 min-h-6 px-2 py-0.5 rounded-full text-[11px] font-mono border transition cursor-pointer shrink-0"
                    [class.bg-sky-50]="pwa.hasPendingUpdate()"
                    [class.text-sky-800]="pwa.hasPendingUpdate()"
                    [class.border-sky-300]="pwa.hasPendingUpdate()"
                    [class.hover:bg-sky-100]="pwa.hasPendingUpdate()"
                    [class.bg-slate-50]="!pwa.hasPendingUpdate()"
                    [class.text-slate-600]="!pwa.hasPendingUpdate()"
                    [class.border-slate-200]="!pwa.hasPendingUpdate()"
                    [class.hover:bg-slate-100]="!pwa.hasPendingUpdate()">
              @if (pwa.hasPendingUpdate()) {
                <span class="w-1.5 h-1.5 rounded-full bg-sky-600" aria-hidden="true"></span>
              }
              <span>v{{ ver.version }}</span>
              @if (pwa.hasPendingUpdate()) {
                <span class="hidden lg:inline font-sans font-semibold text-sky-700">Update</span>
              }
            </button>
          }

          <!-- Desktop Navigation -->
          <nav aria-label="Primary" class="hidden md:flex items-center space-x-1 text-sm">
            <a routerLink="/" [routerLinkActiveOptions]="{ exact: true }" routerLinkActive="bg-slate-100 text-slate-900 font-medium"
               class="px-3 py-1.5 rounded-md text-slate-600 hover:text-slate-900 hover:bg-slate-50 transition">
              Repositories
            </a>
            <a routerLink="/csr/import" routerLinkActive="bg-slate-100 text-slate-900 font-medium"
               class="px-3 py-1.5 rounded-md text-slate-600 hover:text-slate-900 hover:bg-slate-50 transition flex items-center space-x-1.5">
              <span>CSR Migration Hub</span>
              <span class="px-1.5 py-0.5 text-[10px] rounded-full bg-amber-50 text-amber-700 border border-amber-200 font-medium">Mirror</span>
            </a>
          </nav>
        </div>

        <!-- Right Side Header Controls -->
        <div class="flex items-center space-x-1.5 sm:space-x-3 text-xs shrink-0">
          <!-- Install PWA Button (Desktop / Tablet) -->
          @if (pwa.canInstall()) {
            <button type="button"
                    (click)="installApp()"
                    class="hidden sm:inline-flex items-center space-x-1.5 px-3 py-1.5 rounded-lg bg-sky-50 hover:bg-sky-100 text-sky-700 border border-sky-200 font-medium shadow-xs transition cursor-pointer">
              <svg aria-hidden="true" class="w-3.5 h-3.5" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2"
                      d="M4 16v1a3 3 0 003 3h10a3 3 0 003-3v-1m-4-4l-4 4m0 0l-4-4m4 4V4"></path>
              </svg>
              <span>Install App</span>
            </button>
          }

          <!-- New Repository Button -->
          <a routerLink="/new" (click)="mobileMenuOpen.set(false)"
             class="inline-flex items-center space-x-1 sm:space-x-1.5 px-2.5 sm:px-3 py-1.5 rounded-lg bg-emerald-600 hover:bg-emerald-500 text-white font-semibold shadow-xs transition cursor-pointer">
            <svg aria-hidden="true" class="w-3.5 h-3.5" fill="none" stroke="currentColor" viewBox="0 0 24 24">
              <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2.5" d="M12 4v16m8-8H4"></path>
            </svg>
            <span class="hidden sm:inline">New Repository</span>
            <span class="sm:hidden font-medium">New</span>
          </a>

          <!-- User Badge (Desktop) -->
          @if (user(); as me) {
            <div class="hidden lg:flex items-center space-x-2 px-3 py-1.5 rounded-full bg-slate-100 border border-slate-200 text-slate-700">
              <span class="w-2 h-2 rounded-full bg-sky-500" aria-hidden="true"></span>
              <span class="font-medium truncate max-w-[150px]">{{ me.email }}</span>
            </div>
          }

          <!-- App & Version Details Modal Button -->
          <button type="button"
                  (click)="openPwaModal()"
                  aria-label="Application and version details"
                  class="min-h-8 min-w-8 p-1.5 rounded-lg text-slate-500 hover:text-slate-800 hover:bg-slate-100 border border-slate-200 transition cursor-pointer relative inline-flex items-center justify-center">
            @if (pwa.isStandalone()) {
              <span class="inline-flex items-center space-x-1 text-[11px] font-medium text-emerald-700 px-0.5">
                <span class="w-1.5 h-1.5 rounded-full bg-emerald-500" aria-hidden="true"></span>
                <span class="hidden sm:inline">PWA</span>
              </span>
            } @else {
              <svg aria-hidden="true" class="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2"
                      d="M12 18h.01M8 21h8a2 2 0 002-2V5a2 2 0 00-2-2H8a2 2 0 00-2 2v14a2 2 0 002 2z"></path>
              </svg>
            }
            @if (pwa.hasPendingUpdate()) {
              <span class="absolute -top-1 -right-1 w-2.5 h-2.5 rounded-full bg-sky-600 ring-2 ring-white" aria-hidden="true"></span>
            }
          </button>

          <!-- Mobile Hamburger Toggle Button -->
          <button type="button"
                  (click)="mobileMenuOpen.set(!mobileMenuOpen())"
                  [attr.aria-expanded]="mobileMenuOpen()"
                  aria-label="Toggle navigation menu"
                  class="md:hidden min-h-8 min-w-8 p-1.5 rounded-lg text-slate-600 hover:text-slate-900 hover:bg-slate-100 border border-slate-200 transition cursor-pointer inline-flex items-center justify-center">
            @if (mobileMenuOpen()) {
              <svg aria-hidden="true" class="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M6 18L18 6M6 6l12 12"></path>
              </svg>
            } @else {
              <svg aria-hidden="true" class="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M4 6h16M4 12h16M4 18h16"></path>
              </svg>
            }
          </button>
        </div>
      </div>

      <!-- Mobile Dropdown Navigation Menu -->
      @if (mobileMenuOpen()) {
        <div class="md:hidden border-t border-slate-200 bg-white px-4 py-3 space-y-2.5 shadow-lg">
          <nav aria-label="Mobile" class="space-y-1">
            <a routerLink="/" [routerLinkActiveOptions]="{ exact: true }" routerLinkActive="bg-sky-50 text-sky-700 font-semibold"
               (click)="mobileMenuOpen.set(false)"
               class="flex items-center space-x-2.5 px-3 py-2.5 rounded-lg text-slate-700 hover:bg-slate-50 transition text-sm">
              <svg aria-hidden="true" class="w-4 h-4 text-slate-500" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M3 7v10a2 2 0 002 2h14a2 2 0 002-2V9a2 2 0 00-2-2h-6l-2-2H5a2 2 0 00-2 2z"></path>
              </svg>
              <span>Repositories</span>
            </a>
            <a routerLink="/csr/import" routerLinkActive="bg-sky-50 text-sky-700 font-semibold"
               (click)="mobileMenuOpen.set(false)"
               class="flex items-center justify-between px-3 py-2.5 rounded-lg text-slate-700 hover:bg-slate-50 transition text-sm">
              <div class="flex items-center space-x-2.5">
                <svg aria-hidden="true" class="w-4 h-4 text-slate-500" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                  <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M8 7h12m0 0l-4-4m4 4l-4 4m0 6H4m0 0l4 4m-4-4l4-4"></path>
                </svg>
                <span>CSR Migration Hub</span>
              </div>
              <span class="px-2 py-0.5 text-[10px] rounded-full bg-amber-50 text-amber-700 border border-amber-200 font-medium">Mirror</span>
            </a>
            <a routerLink="/new" routerLinkActive="bg-sky-50 text-sky-700 font-semibold"
               (click)="mobileMenuOpen.set(false)"
               class="flex items-center space-x-2.5 px-3 py-2.5 rounded-lg text-slate-700 hover:bg-slate-50 transition text-sm">
              <svg aria-hidden="true" class="w-4 h-4 text-emerald-600" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2.5" d="M12 4v16m8-8H4"></path>
              </svg>
              <span>New Repository</span>
            </a>
          </nav>

          @if (pwa.canInstall()) {
            <div class="pt-2 border-t border-slate-100">
              <button type="button"
                      (click)="installApp()"
                      class="w-full py-2.5 px-3 rounded-lg bg-sky-50 hover:bg-sky-100 text-sky-700 border border-sky-200 text-xs font-semibold flex items-center justify-center space-x-1.5 transition cursor-pointer">
                <svg aria-hidden="true" class="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                  <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2"
                        d="M4 16v1a3 3 0 003 3h10a3 3 0 003-3v-1m-4-4l-4 4m0 0l-4-4m4 4V4"></path>
                </svg>
                <span>Install jynko Application</span>
              </button>
            </div>
          }

          @if (user(); as me) {
            <div class="pt-2 border-t border-slate-100 flex items-center justify-between text-xs text-slate-600 px-3 py-1">
              <span>Signed in:</span>
              <span class="font-medium text-slate-800 truncate max-w-[190px]">{{ me.email }}</span>
            </div>
          }
        </div>
      }
    </header>

    <main class="flex-1 max-w-7xl w-full mx-auto px-3 sm:px-6 lg:px-8 py-4 sm:py-6 pb-[calc(1.5rem+env(safe-area-inset-bottom))]">
      <router-outlet></router-outlet>
    </main>

    <!-- Native Modal Dialog for Application & Version Details -->
    <dialog #pwaDialog
            aria-labelledby="pwa-dialog-title"
            (close)="onPwaDialogClosed()"
            (click)="onDialogBackdropClick($event)"
            class="m-auto rounded-xl shadow-xl border border-slate-200 max-w-md w-[calc(100%-2rem)] p-0 bg-white text-slate-900">
      <div class="p-5 sm:p-6">
        <div class="flex items-start justify-between mb-4">
          <div class="flex items-center space-x-3">
            <div class="w-10 h-10 rounded-lg bg-sky-50 border border-sky-200 flex items-center justify-center text-sky-600 shrink-0">
              <svg aria-hidden="true" class="w-6 h-6" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2"
                      d="M12 18h.01M8 21h8a2 2 0 002-2V5a2 2 0 00-2-2H8a2 2 0 00-2 2v14a2 2 0 002 2z"></path>
              </svg>
            </div>
            <div>
              <h2 id="pwa-dialog-title" class="text-base font-semibold text-slate-900">Application &amp; Version</h2>
              <p class="text-xs text-slate-500">jynko Git Server runtime &amp; PWA status</p>
            </div>
          </div>
          <button type="button"
                  (click)="closePwaModal()"
                  aria-label="Close dialog"
                  class="min-h-8 min-w-8 text-slate-400 hover:text-slate-600 p-1 rounded-lg hover:bg-slate-100 transition cursor-pointer inline-flex items-center justify-center">
            <svg aria-hidden="true" class="w-5 h-5" fill="none" stroke="currentColor" viewBox="0 0 24 24">
              <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M6 18L18 6M6 6l12 12"></path>
            </svg>
          </button>
        </div>

        @if (pwa.hasPendingUpdate()) {
          <div class="mb-4 p-3 rounded-lg bg-sky-50 border border-sky-200 text-xs text-sky-950 space-y-2">
            <div class="flex items-center justify-between gap-2">
              <span class="font-semibold text-sky-900">
                @if (pwa.serverUpdateAvailable() && pwa.latestVersion(); as latest) {
                  Update available: <span class="font-mono">v{{ latest.version }}</span>
                  @if (latest.commit && latest.commit !== 'dev') {
                    <span class="font-mono text-sky-700">({{ latest.commit }})</span>
                  }
                } @else {
                  A new application build is ready
                }
              </span>
            </div>
            <button type="button"
                    (click)="pwa.applyUpdate()"
                    [disabled]="pwa.reloading()"
                    class="w-full min-h-8 py-2 px-3 bg-sky-600 hover:bg-sky-500 disabled:opacity-60 text-white font-semibold rounded-lg shadow-xs transition cursor-pointer">
              {{ pwa.reloading() ? 'Reloading…' : 'Reload & Update Now' }}
            </button>
          </div>
        }

        <div class="space-y-2.5 text-xs mb-5">
          <div class="flex items-center justify-between p-2.5 rounded-lg bg-slate-50 border border-slate-100">
            <span class="text-slate-600 font-medium">Current Version</span>
            @if (pwa.currentVersion(); as ver) {
              <span class="font-mono font-semibold text-slate-800">
                v{{ ver.version }}
                <span class="text-slate-500 font-normal">({{ ver.commit }})</span>
              </span>
            } @else {
              <span class="text-slate-400">Loading…</span>
            }
          </div>

          <div class="flex items-center justify-between p-2.5 rounded-lg bg-slate-50 border border-slate-100">
            <span class="text-slate-600 font-medium">Update Status</span>
            <div class="flex items-center space-x-2">
              @if (pwa.hasPendingUpdate()) {
                <span class="font-semibold text-sky-700">Update ready</span>
              } @else {
                <span class="font-semibold text-emerald-600">Up to date</span>
              }
              <button type="button"
                      (click)="pwa.checkForUpdates(true)"
                      [disabled]="pwa.checkingUpdate() || pwa.isOffline()"
                      class="min-h-6 px-2 py-0.5 rounded-md bg-white hover:bg-slate-100 disabled:opacity-50 border border-slate-200 text-[11px] font-medium text-slate-700 transition cursor-pointer">
                {{ pwa.checkingUpdate() ? 'Checking…' : 'Check now' }}
              </button>
            </div>
          </div>

          <div class="flex items-center justify-between p-2.5 rounded-lg bg-slate-50 border border-slate-100">
            <span class="text-slate-600 font-medium">Display Mode</span>
            <span class="font-semibold text-slate-800">
              {{ pwa.isStandalone() ? 'Standalone App' : 'Browser Window' }}
            </span>
          </div>

          <div class="flex items-center justify-between p-2.5 rounded-lg bg-slate-50 border border-slate-100">
            <span class="text-slate-600 font-medium">Network Status</span>
            <span class="inline-flex items-center space-x-1 font-semibold"
                  [class.text-emerald-600]="pwa.isOnline()"
                  [class.text-amber-600]="pwa.isOffline()">
              <span class="w-1.5 h-1.5 rounded-full"
                    aria-hidden="true"
                    [class.bg-emerald-500]="pwa.isOnline()"
                    [class.bg-amber-500]="pwa.isOffline()"></span>
              <span>{{ pwa.isOnline() ? 'Connected' : 'Offline' }}</span>
            </span>
          </div>
        </div>

        @if (pwa.canInstall()) {
          <div class="mb-4 p-3 rounded-lg bg-sky-50 border border-sky-100 text-xs text-sky-900">
            <p class="font-medium mb-2">Install jynko directly to your device for instant launch and standalone window experience:</p>
            <button type="button"
                    (click)="installApp()"
                    class="w-full min-h-8 py-2 px-3 bg-sky-600 hover:bg-sky-500 text-white font-semibold rounded-lg shadow-xs transition flex items-center justify-center space-x-1.5 cursor-pointer">
              <svg aria-hidden="true" class="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2"
                      d="M4 16v1a3 3 0 003 3h10a3 3 0 003-3v-1m-4-4l-4 4m0 0l-4-4m4 4V4"></path>
              </svg>
              <span>Install Application</span>
            </button>
          </div>
        } @else if (!pwa.isStandalone()) {
          <div class="mb-4 p-3 rounded-lg bg-slate-50 border border-slate-200 text-xs text-slate-600 space-y-1">
            <p class="font-medium text-slate-800">To install on macOS / iOS / Chrome:</p>
            <ul class="list-disc list-inside space-y-0.5 text-slate-600">
              <li><strong class="text-slate-700">Chrome/Edge:</strong> Click install in the URL address bar.</li>
              <li><strong class="text-slate-700">Safari macOS:</strong> File &rarr; Add to Dock...</li>
              <li><strong class="text-slate-700">iOS Safari:</strong> Tap Share &rarr; Add to Home Screen.</li>
            </ul>
          </div>
        }

        <div class="flex justify-end">
          <button type="button"
                  (click)="closePwaModal()"
                  class="min-h-8 px-4 py-1.5 bg-slate-100 hover:bg-slate-200 text-slate-700 text-xs font-medium rounded-lg transition cursor-pointer">
            Close
          </button>
        </div>
      </div>
    </dialog>
  `
})
export class AppComponent implements OnInit {
  private readonly api = inject(ApiService);
  readonly pwa = inject(PwaService);

  @ViewChild('pwaDialog') private pwaDialogRef?: ElementRef<HTMLDialogElement>;

  readonly user = signal<UserMe | null>(null);
  readonly mobileMenuOpen = signal<boolean>(false);

  ngOnInit(): void {
    this.api.getMe().subscribe({
      next: (me) => this.user.set(me)
    });
  }

  openPwaModal(): void {
    const dlg = this.pwaDialogRef?.nativeElement;
    if (dlg && !dlg.open) {
      this.pwa.modalOpen.set(true);
      dlg.showModal();
    }
  }

  closePwaModal(): void {
    const dlg = this.pwaDialogRef?.nativeElement;
    if (dlg?.open) {
      dlg.close();
    }
    this.pwa.modalOpen.set(false);
  }

  onPwaDialogClosed(): void {
    this.pwa.modalOpen.set(false);
  }

  onDialogBackdropClick(event: MouseEvent): void {
    const dlg = this.pwaDialogRef?.nativeElement;
    if (dlg && event.target === dlg) {
      this.closePwaModal();
    }
  }

  installApp(): void {
    void this.pwa.promptInstall();
    this.closePwaModal();
    this.mobileMenuOpen.set(false);
  }
}
