import {
  Component,
  DestroyRef,
  ElementRef,
  HostListener,
  OnInit,
  ViewChild,
  computed,
  inject,
  signal
} from '@angular/core';
import { NavigationEnd, Router, RouterLink, RouterLinkActive, RouterOutlet } from '@angular/router';
import { toSignal } from '@angular/core/rxjs-interop';
import { filter, map } from 'rxjs';
import { RepoContextService } from './core/services/repo-context.service';
import { Repository } from './core/models/api.models';
import { RepoBadgesComponent } from './features/repo/repo-badges.component';
import { isHomeRoute, parseRepoRoute, repoBreadcrumbTitle } from './shared/utils/app-breadcrumbs';
import { visibleRepoDescription } from './shared/utils/repo-header';
import { AuthService } from './core/services/auth.service';
import { PwaService } from './core/services/pwa.service';
import { PullToRefreshComponent } from './shared/components/pull-to-refresh.component';

@Component({
  selector: 'app-root',
  standalone: true,
  imports: [RouterOutlet, RouterLink, RouterLinkActive, PullToRefreshComponent, RepoBadgesComponent],
  template: `
    <!-- Pull-to-refresh gesture & indicator (installed PWA only) -->
    <app-pull-to-refresh></app-pull-to-refresh>

    <!-- Persistent polite live region for screen-reader version/status announcements -->
    <div class="sr-only" aria-live="polite" aria-atomic="true">
      {{ liveStatusMessage() }}
    </div>

    <!-- Session Expired Alert Banner (IAP / OIDC 401 Detection) -->
    @if (auth.sessionExpired()) {
      <div role="alert" data-variant="danger"
           class="ot-banner px-3 sm:px-4 py-2.5 text-xs">
        <div class="w-full flex flex-wrap items-center justify-between gap-2.5">
          <div class="flex items-center space-x-2 min-w-0">
            <svg aria-hidden="true" class="w-4 h-4 text-danger shrink-0" fill="none" stroke="currentColor" viewBox="0 0 24 24">
              <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2"
                    d="M12 9v2m0 4h.01M5.07 19h13.86c1.54 0 2.5-1.67 1.73-3L13.73 4c-.77-1.33-2.69-1.33-3.46 0L3.34 16c-.77 1.33.19 3 1.73 3z"></path>
            </svg>
            <span class="font-medium">
              Your authentication session has expired or is no longer valid. Sign in again to continue.
            </span>
          </div>
          <div class="flex items-center space-x-2 shrink-0">
            @if (auth.isDevAuthMode()) {
              <button type="button"
                      (click)="openSwitchUserModal($event)"
                      data-variant="danger"
                      class="ot-btn xs">
                Choose Dev User
              </button>
            } @else {
              <button type="button"
                      (click)="auth.reauthenticateSession()"
                      data-variant="danger"
                      class="ot-btn xs">
                Sign in again
              </button>
              <button type="button"
                      (click)="auth.switchGoogleAccount()"
                      class="ot-btn outline xs">
                Switch account
              </button>
            }
            <button type="button"
                    (click)="auth.state.dismissSessionExpired()"
                    aria-label="Dismiss session expiration alert"
                    class="ot-btn ghost xs">
              Dismiss
            </button>
          </div>
        </div>
      </div>
    }

    <!-- Top Inline Update Notification Banner -->
    @if (pwa.updateAvailable()) {
      <div role="region" aria-label="Application update notification"
           class="ot-banner px-3 sm:px-4 py-2 text-xs">
        <div class="w-full flex flex-wrap items-center justify-between gap-2.5">
          <div class="flex items-center space-x-2 min-w-0">
            <span class="inline-flex h-2 w-2 rounded-full bg-primary shrink-0" aria-hidden="true"></span>
            @if (pwa.serverUpdateAvailable() && pwa.latestVersion(); as latest) {
              <span class="font-medium">
                New version <strong class="font-semibold font-mono">v{{ latest.version }}</strong>
                @if (latest.commit && latest.commit !== 'dev') {
                  <span class="text-muted-foreground font-mono">({{ latest.commit }})</span>
                }
                is available
                @if (pwa.currentVersion(); as cur) {
                  <span class="text-muted-foreground hidden sm:inline">(running v{{ cur.version }})</span>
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
                    class="ot-btn xs">
              {{ pwa.reloading() ? 'Reloading…' : 'Reload' }}
            </button>
            <button type="button"
                    (click)="pwa.dismissUpdate()"
                    aria-label="Dismiss update notification"
                    class="ot-btn ghost xs">
              Later
            </button>
          </div>
        </div>
      </div>
    }

    @if (pwa.isOffline()) {
      <div role="status" data-variant="warning"
           class="ot-banner px-4 py-1.5 text-xs flex items-center justify-center space-x-2">
        <svg aria-hidden="true" class="w-4 h-4 text-warning shrink-0" fill="none" stroke="currentColor" viewBox="0 0 24 24">
          <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2"
                d="M18.364 5.636a9 9 0 010 12.728m0 0l-2.829-2.829m2.829 2.829L21 21M15.536 8.464a5 5 0 010 7.072m0 0l-2.829-2.829m-4.243 4.243a9 9 0 01-2.828-6.364m0 0L3 3m2.636-2.636a5 5 0 017.072 0"></path>
        </svg>
        <span class="font-medium text-center">You are offline. Cached shell and local assets are active.</span>
      </div>
    }

    <!-- Sticky Mobile & Desktop Responsive Header -->
    <header data-topnav class="sticky top-0 z-30 pt-[env(safe-area-inset-top)]">
      <div class="w-full px-3 sm:px-6 lg:px-8 h-14 flex items-center justify-between gap-3">
        <!-- Logo & Breadcrumb -->
        <div class="flex items-center space-x-2.5 sm:space-x-4 min-w-0">
          <a routerLink="/" (click)="mobileMenuOpen.set(false)"
             aria-label="jynko Git Server home" title="jynko Git Server"
             data-testid="app-home-icon"
             class="flex items-center text-foreground hover:opacity-80 transition shrink-0">
            <span class="inline-flex items-center justify-center w-8 h-8 rounded bg-primary text-primary-foreground shrink-0">
              <svg aria-hidden="true" class="w-5 h-5" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2"
                  d="M8 9l3 3-3 3m5 0h3M5 20h14a2 2 0 002-2V6a2 2 0 00-2-2H5a2 2 0 00-2 2v12a2 2 0 002 2z"></path>
              </svg>
            </span>
          </a>

          <!-- Breadcrumb navigation: "Repositories" on top-level pages, only owner/repo (+ badges) on repository pages (GITS-15) -->
          @if (!auth.devSignedOut()) {
            <nav aria-label="Breadcrumb" class="min-w-0" data-testid="app-breadcrumb">
              <ol class="flex items-center gap-1.5 sm:gap-2 text-sm min-w-0">
                @if (activeRepo(); as r) {
                  <!-- GITS-15: repository pages show only namespace/repo, without the home crumb -->
                  <li class="flex items-center gap-2 min-w-0">
                    <a [routerLink]="['/r', r.owner, r.repo]"
                       [attr.title]="activeRepoTitle()"
                       aria-current="page"
                       data-testid="breadcrumb-repo"
                       class="px-1.5 py-1 font-semibold text-foreground hover:underline transition truncate min-w-0"><span class="font-normal text-muted-foreground">{{ r.owner }}</span><span class="text-faint-foreground font-normal px-0.5">/</span>{{ r.repo }}</a>
                    @if (activeRepoDetails(); as repo) {
                      <app-repo-badges [repository]="repo" [role]="repoCtx.role()"></app-repo-badges>
                    }
                  </li>
                } @else {
                  <li class="shrink-0">
                    <a routerLink="/"
                       aria-current="page"
                       data-testid="breadcrumb-home"
                       class="px-1.5 py-1 rounded transition text-foreground font-semibold">
                      Repositories
                    </a>
                  </li>
                }
              </ol>
            </nav>
          }
        </div>

        <!-- Right Side Header Controls -->
        <div class="flex items-center space-x-1.5 sm:space-x-2 text-xs shrink-0">
          <!-- Refresh Button (installed PWA only: no browser reload control is available there) -->
          @if (pwa.isStandalone()) {
            <button type="button"
                    (click)="refreshApp()"
                    [disabled]="pwa.reloading()"
                    [attr.aria-label]="pwa.reloading() ? 'Refreshing…' : 'Refresh page'"
                    title="Refresh (or pull down from the top of the page)"
                    class="ot-btn outline icon">
              <svg aria-hidden="true" class="w-4 h-4" [class.animate-spin]="pwa.reloading()" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2"
                      d="M4 4v5h.582m15.356 2A8.001 8.001 0 004.582 9m0 0H9m11 11v-5h-.581m0 0a8.003 8.003 0 01-15.357-2m15.357 2H15"></path>
              </svg>
            </button>
          }

          <!-- Install PWA Button (Desktop / Tablet) -->
          @if (pwa.canInstall()) {
            <button type="button"
                    (click)="installApp()"
                    class="ot-btn outline small hidden sm:inline-flex">
              <svg aria-hidden="true" class="w-3.5 h-3.5" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2"
                      d="M4 16v1a3 3 0 003 3h10a3 3 0 003-3v-1m-4-4l-4 4m0 0l-4-4m4 4V4"></path>
              </svg>
              <span>Install App</span>
            </button>
          }

          <!-- User Account Menu (Desktop & Tablet) -->
          @if (user(); as me) {
            <button #accountTrigger
                    id="user-account-trigger"
                    type="button"
                    aria-haspopup="menu"
                    [attr.aria-expanded]="accountMenuOpen()"
                    [attr.commandfor]="'user-account-menu'"
                    [attr.command]="'toggle-popover'"
                    (pointerdown)="onMenuTriggerPointerDown($event)"
                    (click)="onMenuTriggerClick($event)"
                    (keydown)="onMenuTriggerKeydown($event)"
                    class="account-menu-trigger ot-btn outline small hidden md:inline-flex">
              <span class="w-2 h-2 rounded-full shrink-0"
                    [class.bg-warning]="me.allowDevAuth"
                    [class.bg-success]="!me.allowDevAuth"
                    aria-hidden="true"></span>
              <span class="font-medium truncate max-w-[140px] lg:max-w-[180px]">{{ me.email }}</span>
              @if (me.allowDevAuth) {
                <span class="badge" data-variant="warning">DEV</span>
              }
              <svg aria-hidden="true" class="w-3.5 h-3.5 text-muted-foreground shrink-0" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M19 9l-7 7-7-7"></path>
              </svg>
            </button>
            <!-- Immediately after trigger so browsers add no implicit aria-details -->
            <div #accountMenuPopover
                 id="user-account-menu"
                 [attr.popover]="'auto'"
                 (toggle)="onAccountPopoverToggle($event)"
                 class="account-menu-popover w-72 rounded border border-border bg-card shadow-md p-1 text-foreground z-50">
              <div class="px-3 py-2 border-b border-border mb-1">
                <div class="flex items-center justify-between gap-2">
                  <span class="text-[11px] font-medium text-muted-foreground">Signed in as</span>
                  <span class="badge"
                        [attr.data-variant]="me.allowDevAuth ? 'warning' : 'secondary'">
                    {{ authModeLabel(me.authMode, me.allowDevAuth) }}
                  </span>
                </div>
                <p class="text-xs font-semibold text-foreground truncate mt-0.5">{{ me.email }}</p>
              </div>

              <!-- Nested focusgroup inside popover so Chromium preserves focusgroup keyboard navigation -->
              <div #accountFocusGroup
                   [attr.focusgroup]="'menu nomemory'"
                   aria-labelledby="user-account-trigger"
                   (keydown)="onAccountMenuKeydown($event)"
                   (pointermove)="onAccountMenuPointerMove($event)"
                   class="account-menu-group flex flex-col">
                @if (me.allowDevAuth) {
                  <button type="button"
                          (click)="openSwitchUserModal($event)"
                          class="w-full min-h-9 px-3 py-2 rounded text-left text-xs font-medium text-foreground hover:bg-accent flex items-center space-x-2.5 transition cursor-pointer">
                    <svg aria-hidden="true" class="w-4 h-4 text-muted-foreground shrink-0" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                      <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2"
                            d="M16 7a4 4 0 11-8 0 4 4 0 018 0zM12 14a7 7 0 00-7 7h14a7 7 0 00-7-7z"></path>
                    </svg>
                    <span>Switch Dev User…</span>
                  </button>

                  @if (auth.activeDevOverride() && me.email !== auth.defaultDevEmail()) {
                    <button type="button"
                            (click)="resetToDefaultDevUser($event)"
                            class="w-full min-h-9 px-3 py-2 rounded text-left text-xs font-medium text-foreground hover:bg-accent flex items-center space-x-2.5 transition cursor-pointer">
                      <svg aria-hidden="true" class="w-4 h-4 text-muted-foreground shrink-0" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                        <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2"
                              d="M4 4v5h.582m15.356 2A8.001 8.001 0 004.582 9m0 0H9m11 11v-5h-.581m0 0a8.003 8.003 0 01-15.357-2m15.357 2H15"></path>
                      </svg>
                      <span class="truncate">Reset to {{ auth.defaultDevEmail() }}</span>
                    </button>
                  }

                  <hr>

                  <button type="button"
                          (click)="handleSignOut($event)"
                          [disabled]="auth.actionInProgress()"
                          class="w-full min-h-9 px-3 py-2 rounded text-left text-xs font-medium text-danger hover:bg-accent disabled:opacity-60 flex items-center space-x-2.5 transition cursor-pointer">
                    <svg aria-hidden="true" class="w-4 h-4 text-danger shrink-0" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                      <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2"
                            d="M17 16l4-4m0 0l-4-4m4 4H7m6 4v1a3 3 0 01-3 3H6a3 3 0 01-3-3V7a3 3 0 013-3h4a3 3 0 013 3v1"></path>
                    </svg>
                    <span>Sign out</span>
                  </button>
                } @else {
                  <button type="button"
                          (click)="handleSwitchGoogleAccount($event)"
                          [disabled]="auth.actionInProgress()"
                          class="w-full min-h-9 px-3 py-2 rounded text-left text-xs font-medium text-foreground hover:bg-accent disabled:opacity-60 flex items-center space-x-2.5 transition cursor-pointer">
                    <svg aria-hidden="true" class="w-4 h-4 text-muted-foreground shrink-0" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                      <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2"
                            d="M8 7h12m0 0l-4-4m4 4l-4 4m0 6H4m0 0l4 4m-4-4l4-4"></path>
                    </svg>
                    <span>Switch Google Account</span>
                  </button>

                  <hr>

                  <button type="button"
                          (click)="handleSignOut($event)"
                          [disabled]="auth.actionInProgress()"
                          class="w-full min-h-9 px-3 py-2 rounded text-left text-xs font-medium text-danger hover:bg-accent disabled:opacity-60 flex items-center space-x-2.5 transition cursor-pointer">
                    <svg aria-hidden="true" class="w-4 h-4 text-danger shrink-0" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                      <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2"
                            d="M17 16l4-4m0 0l-4-4m4 4H7m6 4v1a3 3 0 01-3 3H6a3 3 0 01-3-3V7a3 3 0 013-3h4a3 3 0 013 3v1"></path>
                    </svg>
                    <span>Sign out (Clear IAP Session)</span>
                  </button>

                  <button type="button"
                          (click)="handleSignOutGoogleCompletely($event)"
                          [disabled]="auth.actionInProgress()"
                          class="w-full min-h-9 px-3 py-2 rounded text-left text-xs font-medium text-muted-foreground hover:bg-accent hover:text-foreground disabled:opacity-60 flex items-center space-x-2.5 transition cursor-pointer">
                    <svg aria-hidden="true" class="w-4 h-4 text-faint-foreground shrink-0" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                      <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2"
                            d="M10 6H6a2 2 0 00-2 2v10a2 2 0 002 2h10a2 2 0 002-2v-4M14 4h6m0 0v6m0-6L10 14"></path>
                    </svg>
                    <span>Sign out of Google Browser</span>
                  </button>
                }
              </div>
            </div>
          } @else if (auth.devSignedOut()) {
            <button type="button"
                    (click)="openSwitchUserModal($event)"
                    class="ot-btn small hidden md:inline-flex">
              <span>Sign in (Dev)</span>
            </button>
          }

          <!-- Color Theme Toggle Button -->
          <button type="button"
                  (click)="toggleTheme()"
                  data-testid="theme-toggle"
                  aria-label="Switch color theme"
                  title="Switch light / dark theme"
                  class="ot-btn outline icon">
            <svg aria-hidden="true" class="theme-icon-sun w-4 h-4" fill="none" stroke="currentColor" stroke-width="2" viewBox="0 0 24 24">
              <circle cx="12" cy="12" r="5"/>
              <line x1="12" y1="1" x2="12" y2="3"/><line x1="12" y1="21" x2="12" y2="23"/>
              <line x1="4.22" y1="4.22" x2="5.64" y2="5.64"/><line x1="18.36" y1="18.36" x2="19.78" y2="19.78"/>
              <line x1="1" y1="12" x2="3" y2="12"/><line x1="21" y1="12" x2="23" y2="12"/>
              <line x1="4.22" y1="19.78" x2="5.64" y2="18.36"/><line x1="18.36" y1="5.64" x2="19.78" y2="4.22"/>
            </svg>
            <svg aria-hidden="true" class="theme-icon-moon w-4 h-4" fill="none" stroke="currentColor" stroke-width="2" viewBox="0 0 24 24">
              <path d="M21 12.79A9 9 0 1 1 11.21 3 7 7 0 0 0 21 12.79z"/>
            </svg>
          </button>

          <!-- App & Version Details Modal Button -->
          <button type="button"
                  (click)="openPwaModal()"
                  aria-label="Application and version details"
                  class="ot-btn outline icon relative">
            @if (pwa.isStandalone()) {
              <span class="inline-flex items-center space-x-1 text-[10px] font-medium text-success px-0.5">
                <span class="w-1.5 h-1.5 rounded-full bg-success" aria-hidden="true"></span>
              </span>
            } @else {
              <svg aria-hidden="true" class="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2"
                      d="M12 18h.01M8 21h8a2 2 0 002-2V5a2 2 0 00-2-2H8a2 2 0 00-2 2v14a2 2 0 002 2z"></path>
              </svg>
            }
            @if (pwa.hasPendingUpdate()) {
              <span class="absolute -top-1 -right-1 w-2.5 h-2.5 rounded-full bg-primary ring-2 ring-background" aria-hidden="true"></span>
            }
          </button>

          <!-- Mobile Hamburger Toggle Button -->
          <button type="button"
                  (click)="mobileMenuOpen.set(!mobileMenuOpen())"
                  [attr.aria-expanded]="mobileMenuOpen()"
                  aria-label="Toggle navigation menu"
                  class="md:hidden ot-btn outline icon">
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
        <div class="md:hidden border-t border-border bg-card px-4 py-3 space-y-2.5 shadow-md">
          @if (!auth.devSignedOut()) {
            <nav aria-label="Mobile" class="space-y-1">
              <a routerLink="/" [routerLinkActiveOptions]="{ exact: true }" routerLinkActive="bg-accent text-foreground font-semibold"
                 (click)="mobileMenuOpen.set(false)"
                 class="flex items-center space-x-2.5 px-3 py-2.5 rounded text-muted-foreground hover:bg-accent hover:text-foreground transition text-sm">
                <svg aria-hidden="true" class="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                  <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M3 7v10a2 2 0 002 2h14a2 2 0 002-2V9a2 2 0 00-2-2h-6l-2-2H5a2 2 0 00-2 2z"></path>
                </svg>
                <span>Repositories</span>
              </a>
              <a routerLink="/csr/import" routerLinkActive="bg-accent text-foreground font-semibold"
                 (click)="mobileMenuOpen.set(false)"
                 class="flex items-center justify-between px-3 py-2.5 rounded text-muted-foreground hover:bg-accent hover:text-foreground transition text-sm">
                <div class="flex items-center space-x-2.5">
                  <svg aria-hidden="true" class="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                    <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M8 7h12m0 0l-4-4m4 4l-4 4m0 6H4m0 0l4 4m-4-4l4-4"></path>
                  </svg>
                  <span>CSR Migration Hub</span>
                </div>
                <span class="badge" data-variant="warning">Mirror</span>
              </a>
            </nav>
          }

          @if (pwa.canInstall()) {
            <div class="pt-2 border-t border-border">
              <button type="button"
                      (click)="installApp()"
                      class="ot-btn outline small w-full">
                <svg aria-hidden="true" class="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                  <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2"
                        d="M4 16v1a3 3 0 003 3h10a3 3 0 003-3v-1m-4-4l-4 4m0 0l-4-4m4 4V4"></path>
                </svg>
                <span>Install jynko Application</span>
              </button>
            </div>
          }

          @if (user(); as me) {
            <div class="pt-2.5 border-t border-border space-y-2">
              <div class="flex items-center justify-between text-xs text-muted-foreground px-3 py-1">
                <span class="inline-flex items-center space-x-1.5">
                  <span>Signed in</span>
                  <span class="badge"
                        [attr.data-variant]="me.allowDevAuth ? 'warning' : 'secondary'">
                    {{ authModeLabel(me.authMode, me.allowDevAuth) }}
                  </span>
                </span>
                <span class="font-semibold text-foreground truncate max-w-[180px]">{{ me.email }}</span>
              </div>

              <div class="grid grid-cols-2 gap-2 px-1">
                @if (me.allowDevAuth) {
                  <button type="button"
                          (click)="openSwitchUserModal($event)"
                          class="ot-btn outline small">
                    Switch User…
                  </button>
                } @else {
                  <button type="button"
                          (click)="handleSwitchGoogleAccount($event)"
                          [disabled]="auth.actionInProgress()"
                          class="ot-btn outline small">
                    Switch Account
                  </button>
                }

                <button type="button"
                        (click)="handleSignOut($event)"
                        [disabled]="auth.actionInProgress()"
                        data-variant="danger"
                        class="ot-btn outline small">
                  Sign out
                </button>
              </div>
            </div>
          } @else if (auth.devSignedOut()) {
            <div class="pt-2 border-t border-border">
              <button type="button"
                      (click)="openSwitchUserModal($event)"
                      class="ot-btn small w-full">
                Sign in (Local Dev)
              </button>
            </div>
          }
        </div>
      }
    </header>

    <!-- GITS-14: repository pages render edge-to-edge so top bar, tabs, toolbar and panes stack without gaps -->
    <main class="flex-1 w-full min-w-0"
          data-testid="app-main"
          [class]="activeRepo() || isHome() ? 'pb-[env(safe-area-inset-bottom)]' : 'px-3 sm:px-6 lg:px-8 py-4 sm:py-6 pb-[calc(1.5rem+env(safe-area-inset-bottom))]'">
      @if (auth.devSignedOut()) {
        <div class="max-w-md mx-auto my-10 card p-6 sm:p-8 text-center space-y-5">
          <div class="w-12 h-12 mx-auto rounded bg-muted border border-border flex items-center justify-center text-warning">
            <svg aria-hidden="true" class="w-6 h-6" fill="none" stroke="currentColor" viewBox="0 0 24 24">
              <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2"
                    d="M17 16l4-4m0 0l-4-4m4 4H7m6 4v1a3 3 0 01-3 3H6a3 3 0 01-3-3V7a3 3 0 013-3h4a3 3 0 013 3v1"></path>
            </svg>
          </div>
          <div class="space-y-1.5">
            <h1 class="text-lg font-semibold text-foreground">Signed out of Local Dev Session</h1>
            <p class="text-xs text-muted-foreground leading-relaxed">
              This browser tab is signed out. Sign back in with the default local account or choose another developer identity to test repository permissions and pull requests.
            </p>
          </div>

          <div class="space-y-2.5">
            <button type="button"
                    (click)="quickSignInDev(null)"
                    [disabled]="auth.actionInProgress()"
                    class="ot-btn small w-full">
              Sign in as {{ auth.defaultDevEmail() }} (Default)
            </button>

            <button type="button"
                    (click)="openSwitchUserModal($event)"
                    [disabled]="auth.actionInProgress()"
                    class="ot-btn outline small w-full">
              Sign in as another user…
            </button>
          </div>
        </div>
      } @else {
        <router-outlet></router-outlet>
      }
    </main>

    <!-- Native Modal Dialog for Local Dev User Switching -->
    <dialog #switchUserDialog
            aria-labelledby="switch-user-dialog-title"
            (close)="onSwitchUserDialogClosed()"
            (click)="onSwitchDialogBackdropClick($event)"
            class="m-auto max-w-md w-[calc(100%-2rem)] p-0">
      <div class="p-5 sm:p-6">
        <div class="flex items-start justify-between mb-4">
          <div class="flex items-center space-x-3">
            <div class="w-10 h-10 rounded bg-muted border border-border flex items-center justify-center text-warning shrink-0">
              <svg aria-hidden="true" class="w-5 h-5" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2"
                      d="M16 7a4 4 0 11-8 0 4 4 0 018 0zM12 14a7 7 0 00-7 7h14a7 7 0 00-7-7z"></path>
              </svg>
            </div>
            <div>
              <h2 id="switch-user-dialog-title" class="text-base font-semibold text-foreground">
                {{ auth.devSignedOut() ? 'Sign in (Local Dev Mode)' : 'Switch Local Dev User' }}
              </h2>
              <p class="text-xs text-muted-foreground">Tab-isolated identity via <span class="code-font">X-Dev-User-Email</span></p>
            </div>
          </div>
          <button type="button"
                  (click)="closeSwitchUserModal()"
                  aria-label="Close switch user dialog"
                  class="ot-btn ghost icon">
            <svg aria-hidden="true" class="w-5 h-5" fill="none" stroke="currentColor" viewBox="0 0 24 24">
              <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M6 18L18 6M6 6l12 12"></path>
            </svg>
          </button>
        </div>

        @if (quickPickDevEmails().length > 0) {
          <div class="mb-4">
            <p class="text-xs font-medium text-foreground mb-2">Quick switch</p>
            <div class="flex flex-wrap gap-1.5">
              @for (candidate of quickPickDevEmails(); track candidate) {
                <button type="button"
                        (click)="selectQuickDevUser(candidate)"
                        [disabled]="auth.actionInProgress()"
                        class="dev-switch-control ot-btn xs"
                        [class.outline]="user()?.email !== candidate">
                  <span class="truncate max-w-[200px]">{{ candidate }}</span>
                  @if (user()?.email === candidate) {
                    <span class="text-[10px] font-semibold opacity-80">(active)</span>
                  }
                </button>
              }
            </div>
          </div>
        }

        <form (submit)="submitSwitchDevUser($event)" novalidate class="space-y-4">
          <div class="space-y-1">
            <label for="dev-switch-email" class="block text-xs font-semibold text-foreground">
              User email address <span aria-hidden="true" class="text-danger">*</span>
            </label>
            <p id="dev-switch-email-hint" class="text-[11px] text-muted-foreground">
              Applies only to this browser tab so you can test authors, collaborators, and reviewers side-by-side.
            </p>
            <input #devEmailInput
                   id="dev-switch-email"
                   name="email"
                   type="email"
                   required
                   autocomplete="email"
                   autocorrect="off"
                   autocapitalize="none"
                   spellcheck="false"
                   enterkeyhint="done"
                   placeholder="reviewer@company.com"
                   [value]="devEmailDraft()"
                   (input)="onDevEmailInput($event)"
                   (blur)="onDevEmailBlur()"
                   [attr.aria-invalid]="devEmailError() ? 'true' : null"
                   [attr.aria-describedby]="devEmailError() ? 'dev-switch-email-hint dev-switch-email-error' : 'dev-switch-email-hint'"
                   class="dev-switch-control ot-input w-full text-sm">
            @if (devEmailError(); as err) {
              <p id="dev-switch-email-error" role="alert" class="text-xs font-medium text-danger pt-0.5">
                {{ err }}
              </p>
            }
          </div>

          <div class="flex items-center justify-between gap-2 pt-1">
            <button type="button"
                    (click)="quickSignInDev(null)"
                    [disabled]="auth.actionInProgress()"
                    class="dev-switch-control ot-btn ghost xs">
              Use default ({{ auth.defaultDevEmail() }})
            </button>

            <div class="flex items-center space-x-2">
              <button type="button"
                      (click)="closeSwitchUserModal()"
                      class="dev-switch-control ot-btn outline small">
                Cancel
              </button>
              <button type="submit"
                      [disabled]="auth.actionInProgress()"
                      class="dev-switch-control ot-btn small">
                {{ auth.actionInProgress() ? 'Switching…' : 'Switch User' }}
              </button>
            </div>
          </div>
        </form>
      </div>
    </dialog>

    <!-- Native Modal Dialog for Application & Version Details -->
    <dialog #pwaDialog
            aria-labelledby="pwa-dialog-title"
            (close)="onPwaDialogClosed()"
            (click)="onDialogBackdropClick($event)"
            class="m-auto max-w-md w-[calc(100%-2rem)] p-0">
      <div class="p-5 sm:p-6">
        <div class="flex items-start justify-between mb-4">
          <div class="flex items-center space-x-3">
            <div class="w-10 h-10 rounded bg-muted border border-border flex items-center justify-center text-foreground shrink-0">
              <svg aria-hidden="true" class="w-6 h-6" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2"
                      d="M12 18h.01M8 21h8a2 2 0 002-2V5a2 2 0 00-2-2H8a2 2 0 00-2 2v14a2 2 0 002 2z"></path>
              </svg>
            </div>
            <div>
              <h2 id="pwa-dialog-title" class="text-base font-semibold text-foreground">Application &amp; Version</h2>
              <p class="text-xs text-muted-foreground">jynko Git Server runtime &amp; PWA status</p>
            </div>
          </div>
          <button type="button"
                  (click)="closePwaModal()"
                  aria-label="Close dialog"
                  class="ot-btn ghost icon">
            <svg aria-hidden="true" class="w-5 h-5" fill="none" stroke="currentColor" viewBox="0 0 24 24">
              <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M6 18L18 6M6 6l12 12"></path>
            </svg>
          </button>
        </div>

        @if (pwa.hasPendingUpdate()) {
          <div class="ot-alert mb-4 text-xs space-y-2">
            <div class="flex items-center justify-between gap-2">
              <span class="font-semibold text-foreground">
                @if (pwa.serverUpdateAvailable() && pwa.latestVersion(); as latest) {
                  Update available: <span class="font-mono">v{{ latest.version }}</span>
                  @if (latest.commit && latest.commit !== 'dev') {
                    <span class="font-mono text-muted-foreground">({{ latest.commit }})</span>
                  }
                } @else {
                  A new application build is ready
                }
              </span>
            </div>
            <button type="button"
                    (click)="pwa.applyUpdate()"
                    [disabled]="pwa.reloading()"
                    class="ot-btn small w-full">
              {{ pwa.reloading() ? 'Reloading…' : 'Reload & Update Now' }}
            </button>
          </div>
        }

        <div class="space-y-2.5 text-xs mb-5">
          <div class="flex items-center justify-between p-2.5 rounded bg-faint border border-border">
            <span class="text-muted-foreground font-medium">Current Version</span>
            @if (pwa.currentVersion(); as ver) {
              <span class="font-mono font-semibold text-foreground">
                v{{ ver.version }}
                <span class="text-muted-foreground font-normal">({{ ver.commit }})</span>
              </span>
            } @else {
              <span class="text-faint-foreground">Loading…</span>
            }
          </div>

          <div class="flex items-center justify-between p-2.5 rounded bg-faint border border-border">
            <span class="text-muted-foreground font-medium">Update Status</span>
            <div class="flex items-center space-x-2">
              @if (pwa.hasPendingUpdate()) {
                <span class="font-semibold text-foreground">Update ready</span>
              } @else {
                <span class="font-semibold text-success">Up to date</span>
              }
              <button type="button"
                      (click)="pwa.checkForUpdates(true)"
                      [disabled]="pwa.checkingUpdate() || pwa.isOffline()"
                      class="ot-btn outline xs">
                {{ pwa.checkingUpdate() ? 'Checking…' : 'Check now' }}
              </button>
            </div>
          </div>

          <div class="flex items-center justify-between p-2.5 rounded bg-faint border border-border">
            <span class="text-muted-foreground font-medium">Display Mode</span>
            <span class="font-semibold text-foreground">
              {{ pwa.isStandalone() ? 'Standalone App' : 'Browser Window' }}
            </span>
          </div>

          <div class="flex items-center justify-between p-2.5 rounded bg-faint border border-border">
            <span class="text-muted-foreground font-medium">Network Status</span>
            <span class="inline-flex items-center space-x-1 font-semibold"
                  [class.text-success]="pwa.isOnline()"
                  [class.text-warning]="pwa.isOffline()">
              <span class="w-1.5 h-1.5 rounded-full"
                    aria-hidden="true"
                    [class.bg-success]="pwa.isOnline()"
                    [class.bg-warning]="pwa.isOffline()"></span>
              <span>{{ pwa.isOnline() ? 'Connected' : 'Offline' }}</span>
            </span>
          </div>

          <div class="flex items-center justify-between p-2.5 rounded bg-faint border border-border">
            <span class="text-muted-foreground font-medium">Theme</span>
            <div role="group" aria-label="Color theme" class="ot-tablist">
              <button type="button" (click)="setTheme('system')" [attr.aria-pressed]="themePreference() === 'system'" class="ot-tab">
                System ({{ systemPrefersDark() ? 'Dark' : 'Light' }})
              </button>
              <button type="button" (click)="setTheme('light')" [attr.aria-pressed]="themePreference() === 'light'" class="ot-tab">
                Light
              </button>
              <button type="button" (click)="setTheme('dark')" [attr.aria-pressed]="themePreference() === 'dark'" class="ot-tab">
                Dark
              </button>
            </div>
          </div>
        </div>

        @if (pwa.canInstall()) {
          <div class="ot-alert mb-4 text-xs">
            <p class="font-medium mb-2">Install jynko directly to your device for instant launch and standalone window experience:</p>
            <button type="button"
                    (click)="installApp()"
                    class="ot-btn small w-full">
              <svg aria-hidden="true" class="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2"
                      d="M4 16v1a3 3 0 003 3h10a3 3 0 003-3v-1m-4-4l-4 4m0 0l-4-4m4 4V4"></path>
              </svg>
              <span>Install Application</span>
            </button>
          </div>
        } @else if (!pwa.isStandalone()) {
          <div class="mb-4 p-3 rounded bg-faint border border-border text-xs text-muted-foreground space-y-1">
            <p class="font-medium text-foreground">To install on macOS / iOS / Chrome:</p>
            <ul class="list-disc list-inside space-y-0.5">
              <li><strong class="text-foreground">Chrome/Edge:</strong> Click install in the URL address bar.</li>
              <li><strong class="text-foreground">Safari macOS:</strong> File &rarr; Add to Dock...</li>
              <li><strong class="text-foreground">iOS Safari:</strong> Tap Share &rarr; Add to Home Screen.</li>
            </ul>
          </div>
        }

        <div class="flex justify-end">
          <button type="button"
                  (click)="closePwaModal()"
                  class="ot-btn outline small">
            Close
          </button>
        </div>
      </div>
    </dialog>
  `
})
export class AppComponent implements OnInit {
  readonly auth = inject(AuthService);
  readonly pwa = inject(PwaService);
  readonly repoCtx = inject(RepoContextService);
  private readonly router = inject(Router);
  private readonly destroyRef = inject(DestroyRef);

  protected readonly Boolean = Boolean;

  readonly themePreference = signal<'system' | 'light' | 'dark'>(this.readStoredTheme());
  readonly systemPrefersDark = signal<boolean>(this.readSystemPrefersDark());

  /** Current router URL (after redirects). */
  private readonly currentUrl = toSignal(
    this.router.events.pipe(
      filter((e): e is NavigationEnd => e instanceof NavigationEnd),
      map((e) => e.urlAfterRedirects)
    ),
    { initialValue: this.router.url }
  );
  /** GITS-14: repository shown in the top bar breadcrumb (null outside `/r/:owner/:repo`). */
  readonly activeRepo = computed(() => parseRepoRoute(this.currentUrl()));
  /** Loaded details of the active repository (badges), only once they match the URL. */
  readonly activeRepoDetails = computed<Repository | null>(() => {
    const r = this.activeRepo();
    const repo = this.repoCtx.repository();
    return r && repo && repo.owner === r.owner && repo.name === r.repo ? repo : null;
  });
  readonly activeRepoDescription = computed<string>(() => visibleRepoDescription(this.activeRepoDetails()));
  /** GITS-15: tooltip for the repo breadcrumb (`owner/repo` + description). */
  readonly activeRepoTitle = computed<string>(() => repoBreadcrumbTitle(this.activeRepo(), this.activeRepoDescription()));
  /** GITS-15: the home page (repository table) renders edge-to-edge, without page padding. */
  readonly isHome = computed<boolean>(() => isHomeRoute(this.currentUrl()));

  @ViewChild('pwaDialog') private pwaDialogRef?: ElementRef<HTMLDialogElement>;
  @ViewChild('switchUserDialog') private switchUserDialogRef?: ElementRef<HTMLDialogElement>;
  @ViewChild('devEmailInput') private devEmailInputRef?: ElementRef<HTMLInputElement>;
  @ViewChild('accountTrigger') private accountTriggerRef?: ElementRef<HTMLButtonElement>;
  @ViewChild('accountMenuPopover') private accountMenuPopoverRef?: ElementRef<HTMLElement>;
  @ViewChild('accountFocusGroup') private accountFocusGroupRef?: ElementRef<HTMLElement>;

  readonly user = this.auth.user;
  readonly mobileMenuOpen = signal<boolean>(false);
  readonly accountMenuOpen = signal<boolean>(false);
  readonly devEmailDraft = signal<string>('');
  readonly devEmailEdited = signal<boolean>(false);
  readonly devEmailError = signal<string>('');
  private readonly authAnnouncement = signal<string>('');

  readonly liveStatusMessage = computed<string>(() => {
    return this.authAnnouncement() || this.pwa.liveAnnouncement();
  });

  readonly quickPickDevEmails = computed<string[]>(() => {
    const merged = [
      this.auth.defaultDevEmail(),
      ...this.auth.recentDevUsers(),
      ...this.auth.suggestedDevPersonas
    ];
    return Array.from(new Set(merged.map((e) => e.trim().toLowerCase()).filter((e) => e.includes('@')))).slice(0, 6);
  });

  private pointerPressedTrigger = false;
  private enterMenuOnOpen = false;

  ngOnInit(): void {
    this.auth.loadCurrentUser();
    this.initThemeListeners();
  }

  toggleTheme(): void {
    const sys: 'light' | 'dark' = this.systemPrefersDark() ? 'dark' : 'light';
    const pref = this.themePreference();
    const rendered: 'light' | 'dark' = pref === 'system' ? sys : pref;
    const target: 'light' | 'dark' = rendered === 'dark' ? 'light' : 'dark';
    this.setTheme(target === sys ? 'system' : target);
  }

  setTheme(mode: 'system' | 'light' | 'dark'): void {
    this.themePreference.set(mode);
    if (typeof document !== 'undefined') {
      const meta = document.querySelector('meta[name="color-scheme"]');
      if (meta) {
        meta.setAttribute('content', mode === 'system' ? 'light dark' : mode);
      }
    }
    try {
      if (typeof localStorage !== 'undefined') {
        if (mode === 'system') {
          localStorage.removeItem('color-scheme');
        } else {
          localStorage.setItem('color-scheme', mode);
        }
      }
    } catch {
      // Ignore storage failures (private mode / blocked storage)
    }
  }

  private initThemeListeners(): void {
    if (typeof window === 'undefined') {
      return;
    }
    const mq = typeof window.matchMedia === 'function' ? window.matchMedia('(prefers-color-scheme: dark)') : null;
    if (mq) {
      const onMediaChange = (e: MediaQueryListEvent) => this.systemPrefersDark.set(e.matches);
      mq.addEventListener('change', onMediaChange);
      this.destroyRef.onDestroy(() => mq.removeEventListener('change', onMediaChange));
    }
    const onStorage = (e: StorageEvent) => {
      if (e.key === 'color-scheme') {
        const next = this.readStoredTheme();
        this.themePreference.set(next);
        const meta = document.querySelector('meta[name="color-scheme"]');
        if (meta) {
          meta.setAttribute('content', next === 'system' ? 'light dark' : next);
        }
      }
    };
    window.addEventListener('storage', onStorage);
    this.destroyRef.onDestroy(() => window.removeEventListener('storage', onStorage));
  }

  private readStoredTheme(): 'system' | 'light' | 'dark' {
    try {
      if (typeof localStorage !== 'undefined') {
        const stored = localStorage.getItem('color-scheme');
        if (stored === 'light' || stored === 'dark') {
          return stored;
        }
      }
    } catch {
      // Ignore storage access errors
    }
    return 'system';
  }

  private readSystemPrefersDark(): boolean {
    try {
      return typeof window !== 'undefined' && typeof window.matchMedia === 'function'
        ? window.matchMedia('(prefers-color-scheme: dark)').matches
        : false;
    } catch {
      return false;
    }
  }

  refreshApp(): void {
    this.mobileMenuOpen.set(false);
    void this.pwa.refreshApp();
  }

  authModeLabel(authMode?: string, allowDevAuth?: boolean): string {
    if (allowDevAuth || authMode === 'dev') {
      return 'Local Dev';
    }
    if (authMode === 'oidc') {
      return 'Google OIDC';
    }
    return 'Cloud IAP';
  }

  // --- Account Popover Menu Interaction (modern-web-guidance `menu` pattern + fallbacks) ---

  onMenuTriggerPointerDown(event: PointerEvent): void {
    event.preventDefault();
    this.pointerPressedTrigger = true;
  }

  onMenuTriggerClick(event: MouseEvent): void {
    const fromPointer = this.pointerPressedTrigger || event.detail > 0;
    this.pointerPressedTrigger = false;

    if (this.supportsInvokerCommands()) {
      this.enterMenuOnOpen = !fromPointer;
      return;
    }

    event.preventDefault();
    const popover = this.accountMenuPopoverRef?.nativeElement;
    const trigger = this.accountTriggerRef?.nativeElement;
    if (!popover || !trigger) {
      return;
    }
    if (this.isPopoverOpen(popover)) {
      this.closeAccountMenu({ fromPointer });
    } else {
      this.enterMenuOnOpen = !fromPointer;
      this.openPopoverWithSource(popover, trigger);
    }
  }

  onMenuTriggerKeydown(event: KeyboardEvent): void {
    if (event.key !== 'ArrowDown') {
      return;
    }
    event.preventDefault();
    const popover = this.accountMenuPopoverRef?.nativeElement;
    const trigger = this.accountTriggerRef?.nativeElement;
    if (!popover || !trigger) {
      return;
    }
    if (this.isPopoverOpen(popover)) {
      this.focusFirstMenuItem();
    } else {
      this.enterMenuOnOpen = true;
      trigger.click();
    }
  }

  onAccountPopoverToggle(event: Event): void {
    const popover = this.accountMenuPopoverRef?.nativeElement;
    const trigger = this.accountTriggerRef?.nativeElement;
    if (!popover) {
      return;
    }
    const toggleState = (event as { newState?: string }).newState;
    const isOpen = toggleState ? toggleState === 'open' : this.isPopoverOpen(popover);
    this.accountMenuOpen.set(isOpen);
    this.applyFocusgroupFallbackRoles();

    if (!isOpen) {
      this.enterMenuOnOpen = false;
      return;
    }

    if (trigger && !this.supportsAnchorPositioning()) {
      this.positionMenuFallback(popover, trigger);
    }

    if (this.enterMenuOnOpen) {
      this.enterMenuOnOpen = false;
      this.focusFirstMenuItem();
    } else if (trigger) {
      this.focusElement(trigger, false);
    }
  }

  onAccountMenuKeydown(event: KeyboardEvent): void {
    if (event.key === 'Escape') {
      event.preventDefault();
      event.stopPropagation();
      this.closeAccountMenu({ fromPointer: false });
      return;
    }

    if (event.key === 'Tab') {
      this.hidePopoverElement(this.accountMenuPopoverRef?.nativeElement);
      return;
    }

    const items = this.getEnabledMenuItems();
    if (items.length === 0) {
      return;
    }

    const current = items.indexOf(document.activeElement as HTMLButtonElement);
    if (event.key === 'Home' || event.key === 'End') {
      event.preventDefault();
      const target = event.key === 'Home' ? items[0] : items[items.length - 1];
      target.focus({ preventScroll: true });
      return;
    }

    if (!this.supportsNativeFocusgroup() && (event.key === 'ArrowDown' || event.key === 'ArrowUp')) {
      event.preventDefault();
      event.stopImmediatePropagation();
      const nextIndex =
        current < 0
          ? 0
          : (current + (event.key === 'ArrowUp' ? -1 : 1) + items.length) % items.length;
      items[nextIndex].focus({ preventScroll: true });
    }
  }

  onAccountMenuPointerMove(event: PointerEvent): void {
    const group = this.accountFocusGroupRef?.nativeElement;
    if (!group) {
      return;
    }
    const button = (event.target as HTMLElement | null)?.closest('button');
    if (button && group.contains(button) && !button.disabled) {
      this.focusElement(button, false);
    }
  }

  @HostListener('document:pointerdown', ['$event'])
  onDocumentPointerDown(event: PointerEvent): void {
    if (!this.accountMenuOpen() || this.supportsNativePopover()) {
      return;
    }
    const target = event.target as Node | null;
    if (!target) {
      return;
    }
    const trigger = this.accountTriggerRef?.nativeElement;
    const popover = this.accountMenuPopoverRef?.nativeElement;
    if (trigger?.contains(target) || popover?.contains(target)) {
      return;
    }
    this.hidePopoverElement(popover);
  }

  @HostListener('document:focusin', ['$event'])
  onDocumentFocusIn(event: FocusEvent): void {
    if (!this.accountMenuOpen()) {
      return;
    }
    const target = event.target as Node | null;
    if (!target) {
      return;
    }
    const trigger = this.accountTriggerRef?.nativeElement;
    const popover = this.accountMenuPopoverRef?.nativeElement;
    if (trigger?.contains(target) || popover?.contains(target)) {
      return;
    }
    this.hidePopoverElement(popover);
  }

  // --- Sign-Out & Account Switching Handlers ---

  handleSwitchGoogleAccount(event: MouseEvent): void {
    this.closeAccountMenu({ fromPointer: event.detail > 0 });
    this.mobileMenuOpen.set(false);
    this.announce('Redirecting to Google Account Chooser…');
    this.auth.switchGoogleAccount();
  }

  handleSignOut(event: MouseEvent): void {
    this.closeAccountMenu({ fromPointer: event.detail > 0 });
    this.mobileMenuOpen.set(false);
    this.announce('Signing out…');
    this.auth.signOut();
  }

  handleSignOutGoogleCompletely(event: MouseEvent): void {
    this.closeAccountMenu({ fromPointer: event.detail > 0 });
    this.mobileMenuOpen.set(false);
    this.announce('Signing out of Google session…');
    this.auth.signOutGoogleCompletely();
  }

  resetToDefaultDevUser(event: MouseEvent): void {
    this.closeAccountMenu({ fromPointer: event.detail > 0 });
    this.mobileMenuOpen.set(false);
    this.quickSignInDev(null);
  }

  openSwitchUserModal(event?: Event): void {
    const fromPointer = event instanceof MouseEvent ? event.detail > 0 : false;
    this.closeAccountMenu({ fromPointer, restoreFocus: false });
    this.mobileMenuOpen.set(false);

    this.devEmailDraft.set(this.user()?.email ?? '');
    this.devEmailEdited.set(false);
    this.devEmailError.set('');

    const dlg = this.switchUserDialogRef?.nativeElement;
    if (dlg && !dlg.open) {
      dlg.showModal();
      setTimeout(() => {
        this.devEmailInputRef?.nativeElement.focus();
      }, 0);
    }
  }

  closeSwitchUserModal(): void {
    const dlg = this.switchUserDialogRef?.nativeElement;
    if (dlg?.open) {
      dlg.close();
    }
  }

  onSwitchUserDialogClosed(): void {
    this.devEmailError.set('');
  }

  onSwitchDialogBackdropClick(event: MouseEvent): void {
    const dlg = this.switchUserDialogRef?.nativeElement;
    if (dlg && event.target === dlg) {
      this.closeSwitchUserModal();
    }
  }

  onDevEmailInput(event: Event): void {
    const value = (event.target as HTMLInputElement).value;
    this.devEmailDraft.set(value);
    this.devEmailEdited.set(true);
    if (this.devEmailError() && this.auth.isValidEmail(value)) {
      this.devEmailError.set('');
    }
  }

  onDevEmailBlur(): void {
    if (!this.devEmailEdited()) {
      return;
    }
    const trimmed = this.devEmailDraft().trim();
    if (trimmed && !this.auth.isValidEmail(trimmed)) {
      this.devEmailError.set('Enter a valid email address (for example, reviewer@company.com).');
    }
  }

  selectQuickDevUser(email: string): void {
    this.devEmailDraft.set(email);
    this.devEmailError.set('');
    this.quickSignInDev(email);
  }

  submitSwitchDevUser(event: Event): void {
    event.preventDefault();
    const email = this.devEmailDraft().trim().toLowerCase();
    if (!this.auth.isValidEmail(email)) {
      this.devEmailError.set('Enter a valid email address (for example, reviewer@company.com).');
      this.devEmailInputRef?.nativeElement.focus();
      return;
    }
    this.devEmailError.set('');
    this.quickSignInDev(email);
  }

  quickSignInDev(email: string | null): void {
    this.auth.switchDevUser(email).subscribe({
      next: (me) => {
        this.closeSwitchUserModal();
        this.announce(`Signed in as ${me.email}`);
      },
      error: (err: unknown) => {
        const msg = err instanceof Error ? err.message : 'Failed to switch local development user.';
        this.devEmailError.set(msg);
        this.devEmailInputRef?.nativeElement.focus();
      }
    });
  }

  // --- PWA Modal Handlers ---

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

  // --- Private Popover / Focus Helpers ---

  private closeAccountMenu(opts: { fromPointer: boolean; restoreFocus?: boolean }): void {
    const popover = this.accountMenuPopoverRef?.nativeElement;
    const trigger = this.accountTriggerRef?.nativeElement;
    if (!popover || !this.isPopoverOpen(popover)) {
      return;
    }
    if (opts.restoreFocus !== false && trigger) {
      this.focusElement(trigger, !opts.fromPointer);
    }
    this.hidePopoverElement(popover);
  }

  private focusFirstMenuItem(): void {
    const items = this.getEnabledMenuItems();
    if (items.length > 0) {
      items[0].focus({ preventScroll: true });
    }
  }

  private getEnabledMenuItems(): HTMLButtonElement[] {
    const group = this.accountFocusGroupRef?.nativeElement;
    if (!group) {
      return [];
    }
    return Array.from(group.querySelectorAll('button')).filter(
      (btn) => btn.closest('[focusgroup]') === group && !btn.disabled && btn.getAttribute('aria-disabled') !== 'true'
    );
  }

  private applyFocusgroupFallbackRoles(): void {
    if (this.supportsNativeFocusgroup()) {
      return;
    }
    const group = this.accountFocusGroupRef?.nativeElement;
    if (!group) {
      return;
    }
    group.setAttribute('role', 'menu');
    group.querySelectorAll('button:not([role])').forEach((item) => {
      item.setAttribute('role', 'menuitem');
    });
  }

  private positionMenuFallback(popover: HTMLElement, trigger: HTMLElement): void {
    if (typeof window === 'undefined') {
      return;
    }
    const triggerRect = trigger.getBoundingClientRect();
    const menuRect = popover.getBoundingClientRect();
    const menuWidth = menuRect.width || 288;
    const menuHeight = menuRect.height || 180;
    const margin = 8;

    let left = triggerRect.right - menuWidth;
    if (left < margin) {
      left = Math.min(triggerRect.left, Math.max(margin, window.innerWidth - menuWidth - margin));
    }
    if (left + menuWidth > window.innerWidth - margin) {
      left = Math.max(margin, window.innerWidth - menuWidth - margin);
    }

    let top = triggerRect.bottom + 6;
    if (top + menuHeight > window.innerHeight - margin && triggerRect.top - menuHeight - 6 >= margin) {
      top = triggerRect.top - menuHeight - 6;
    }

    popover.style.left = `${Math.round(left)}px`;
    popover.style.top = `${Math.round(top)}px`;
  }

  private openPopoverWithSource(popover: HTMLElement, source: HTMLElement): void {
    const anyPopover = popover as HTMLElement & {
      showPopover?: (options?: { source?: HTMLElement }) => void;
    };
    if (typeof anyPopover.showPopover === 'function') {
      try {
        anyPopover.showPopover({ source });
      } catch {
        anyPopover.showPopover();
      }
      return;
    }
    popover.classList.add(':popover-open');
    this.onAccountPopoverToggle({ newState: 'open' } as unknown as Event);
  }

  private hidePopoverElement(popover?: HTMLElement): void {
    if (!popover || !this.isPopoverOpen(popover)) {
      return;
    }
    const anyPopover = popover as HTMLElement & { hidePopover?: () => void };
    if (typeof anyPopover.hidePopover === 'function') {
      anyPopover.hidePopover();
      return;
    }
    popover.classList.remove(':popover-open');
    this.onAccountPopoverToggle({ newState: 'closed' } as unknown as Event);
  }

  private isPopoverOpen(popover: HTMLElement): boolean {
    try {
      if (popover.matches(':popover-open')) {
        return true;
      }
    } catch {
      // Older engines without :popover-open pseudo-class
    }
    return popover.classList.contains(':popover-open');
  }

  private focusElement(el: HTMLElement, focusVisible: boolean): void {
    try {
      (el as HTMLElement & { focus: (opts?: FocusOptions & { focusVisible?: boolean }) => void }).focus({
        preventScroll: true,
        focusVisible
      });
    } catch {
      el.focus({ preventScroll: true });
    }
  }

  private supportsNativePopover(): boolean {
    return typeof HTMLElement !== 'undefined' && Object.hasOwn(HTMLElement.prototype, 'popover');
  }

  private supportsInvokerCommands(): boolean {
    return typeof HTMLButtonElement !== 'undefined' && 'commandForElement' in HTMLButtonElement.prototype;
  }

  private supportsNativeFocusgroup(): boolean {
    return typeof HTMLElement !== 'undefined' && 'focusGroup' in HTMLElement.prototype;
  }

  private supportsAnchorPositioning(): boolean {
    return typeof CSS !== 'undefined' && typeof CSS.supports === 'function' && CSS.supports('position-area', 'block-end');
  }

  private announce(msg: string): void {
    this.authAnnouncement.set(msg);
  }
}
