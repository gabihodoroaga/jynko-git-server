import { Component, OnInit, inject, signal } from '@angular/core';
import { CommonModule } from '@angular/common';
import { ActivatedRoute, RouterLink, RouterLinkActive, RouterOutlet } from '@angular/router';
import { RepoContextService } from '../../core/services/repo-context.service';

@Component({
  selector: 'app-repo-shell',
  standalone: true,
  imports: [CommonModule, RouterOutlet, RouterLink, RouterLinkActive],
  template: `
    @if (ctx.error()) {
      <div class="p-4 rounded-xl bg-rose-50 border border-rose-200 text-sm text-rose-700">
        {{ ctx.error() }}
      </div>
    } @else {
      @if (ctx.repository(); as repo) {
      <div class="space-y-5">
        <!-- Repository Header & Clone URL Bar -->
        <div class="bg-white border border-slate-200 rounded-xl p-4 sm:p-5 shadow-xs">
          <div class="flex flex-col lg:flex-row lg:items-center justify-between gap-4">
            <div class="space-y-1 min-w-0">
              <div class="flex items-center flex-wrap gap-2">
                <a [routerLink]="['/r', repo.owner, repo.name]" class="text-lg sm:text-xl font-bold text-slate-900 hover:text-sky-600 transition break-all">
                  {{ repo.owner }} <span class="text-slate-400 font-normal">/</span> {{ repo.name }}
                </a>
                <span class="px-2.5 py-0.5 text-xs rounded-full border font-medium shrink-0"
                      [class]="repo.visibility === 'internal' ? 'bg-sky-50 text-sky-700 border-sky-200' : 'bg-slate-100 text-slate-700 border-slate-200'">
                  {{ repo.visibility }}
                </span>
                <span class="px-2 py-0.5 text-[11px] rounded-full bg-emerald-50 text-emerald-700 border border-emerald-200 font-medium shrink-0">
                  Role: {{ ctx.role() }}
                </span>
                @if (repo.csrRepoName) {
                  <span class="px-2.5 py-0.5 text-xs rounded-full bg-amber-50 text-amber-800 border border-amber-200 font-medium truncate max-w-full">
                    CSR Mirror: {{ repo.csrProject }}/{{ repo.csrRepoName }}
                  </span>
                }
              </div>
              @if (repo.description) {
                <p class="text-sm text-slate-600 break-words">{{ repo.description }}</p>
              }
            </div>

            <!-- Copyable Smart HTTP Clone URL & IAP Auth Helper -->
            <div class="flex items-center flex-wrap gap-2">
              <div class="flex items-center justify-between space-x-2 bg-slate-50 border border-slate-200 rounded-lg px-2.5 sm:px-3 py-1.5 text-xs max-w-full overflow-hidden">
                <span class="text-slate-500 font-medium shrink-0">HTTP</span>
                <code class="code-font text-slate-800 select-all truncate max-w-[140px] xs:max-w-[200px] sm:max-w-xs md:max-w-none">{{ cloneUrl(repo.owner, repo.name) }}</code>
                <button type="button" (click)="copyCloneUrl(repo.owner, repo.name)"
                        class="px-2 py-0.5 rounded bg-white hover:bg-slate-100 text-slate-700 border border-slate-200 font-medium transition cursor-pointer shrink-0">
                  {{ copied() ? 'Copied!' : 'Copy' }}
                </button>
              </div>

              <button type="button" (click)="showIapModal.set(true)"
                      class="px-2.5 py-1.5 rounded-lg bg-sky-50 hover:bg-sky-100 text-sky-700 border border-sky-200 text-xs font-semibold transition cursor-pointer flex items-center gap-1.5 shadow-2xs shrink-0">
                <span>🔑</span>
                <span>Git Auth (IAP)</span>
              </button>
            </div>
          </div>

          <!-- Git IAP Authentication Modal -->
          @if (showIapModal()) {
            <div class="fixed inset-0 z-50 flex items-center justify-center p-3 sm:p-4 bg-slate-900/40 backdrop-blur-xs"
                 (click)="showIapModal.set(false)">
              <div class="bg-white rounded-2xl border border-slate-200 shadow-2xl max-w-2xl w-full p-4 sm:p-6 space-y-4 sm:space-y-5 text-left max-h-[90vh] overflow-y-auto"
                   (click)="$event.stopPropagation()">
                <div class="flex items-start justify-between">
                  <div class="space-y-1">
                    <div class="flex items-center space-x-2">
                      <span class="text-xl">🔑</span>
                      <h3 class="text-base sm:text-lg font-bold text-slate-900">Git Authentication with Identity-Aware Proxy (IAP)</h3>
                    </div>
                    <p class="text-xs text-slate-500">
                      When accessing Jinko Git Server behind Google Cloud IAP, terminal Git operations require an authenticated Google Cloud identity token.
                    </p>
                  </div>
                  <button type="button" (click)="showIapModal.set(false)"
                          class="text-slate-400 hover:text-slate-600 p-1 text-lg rounded-lg hover:bg-slate-100 transition cursor-pointer">
                    ✕
                  </button>
                </div>

                <!-- Option 1: Automatic Credential Helper (Recommended) -->
                <div class="space-y-2 bg-slate-50 border border-slate-200 rounded-xl p-3 sm:p-4">
                  <div class="flex items-center justify-between">
                    <span class="text-xs font-semibold text-slate-800">1. Automatic Credential Helper (Recommended — run once)</span>
                    <button type="button" (click)="copyText(credentialHelperCmd(), 'helper')"
                            class="px-2 py-0.5 text-xs rounded bg-white hover:bg-slate-100 text-slate-700 border border-slate-200 font-medium transition cursor-pointer">
                      {{ copiedHelper() ? 'Copied!' : 'Copy' }}
                    </button>
                  </div>
                  <p class="text-xs text-slate-600">
                    Configures Git to dynamically generate fresh identity tokens using the Google Cloud CLI (<code class="code-font bg-white px-1 py-0.5 rounded border border-slate-200">gcloud</code>) for all pushes and pulls:
                  </p>
                  <pre class="code-font text-xs bg-slate-900 text-slate-100 p-3 rounded-lg overflow-x-auto whitespace-pre-wrap break-all sm:break-normal">{{ credentialHelperCmd() }}</pre>
                </div>

                <!-- Option 2: Single-Command Quick Clone -->
                <div class="space-y-2 bg-slate-50 border border-slate-200 rounded-xl p-3 sm:p-4">
                  <div class="flex items-center justify-between">
                    <span class="text-xs font-semibold text-slate-800">2. Quick Clone (Single command with inline token)</span>
                    <button type="button" (click)="copyText(singleCloneCmd(repo.owner, repo.name), 'clone')"
                            class="px-2 py-0.5 text-xs rounded bg-white hover:bg-slate-100 text-slate-700 border border-slate-200 font-medium transition cursor-pointer">
                      {{ copiedClone() ? 'Copied!' : 'Copy' }}
                    </button>
                  </div>
                  <p class="text-xs text-slate-600">Injects the identity token directly via an HTTP header for this clone:</p>
                  <pre class="code-font text-xs bg-slate-900 text-slate-100 p-3 rounded-lg overflow-x-auto whitespace-pre-wrap break-all sm:break-normal">{{ singleCloneCmd(repo.owner, repo.name) }}</pre>
                </div>

                <!-- Option 3: Per-Repository Config -->
                <div class="space-y-2 bg-slate-50 border border-slate-200 rounded-xl p-3 sm:p-4">
                  <div class="flex items-center justify-between">
                    <span class="text-xs font-semibold text-slate-800">3. Per-Repository Config (Run inside cloned directory)</span>
                    <button type="button" (click)="copyText(repoConfigCmd(), 'repoCfg')"
                            class="px-2 py-0.5 text-xs rounded bg-white hover:bg-slate-100 text-slate-700 border border-slate-200 font-medium transition cursor-pointer">
                      {{ copiedRepoCfg() ? 'Copied!' : 'Copy' }}
                    </button>
                  </div>
                  <pre class="code-font text-xs bg-slate-900 text-slate-100 p-3 rounded-lg overflow-x-auto whitespace-pre-wrap break-all sm:break-normal">{{ repoConfigCmd() }}</pre>
                </div>

                <div class="text-[11px] text-slate-600 bg-sky-50/70 border border-sky-100 rounded-lg p-3">
                  💡 <strong>Prerequisite:</strong> Ensure you are logged into Google Cloud via <code class="code-font bg-white px-1.5 py-0.5 rounded border border-sky-200">gcloud auth login</code> and your Google account has been granted access to the IAP service.
                </div>

                <div class="flex justify-end pt-1">
                  <button type="button" (click)="showIapModal.set(false)"
                          class="px-4 py-1.5 text-xs rounded-lg bg-slate-800 hover:bg-slate-900 text-white font-medium transition cursor-pointer">
                    Done
                  </button>
                </div>
              </div>
            </div>
          }

          <!-- Instant Sub-Navigation Tabs (Horizontal swipeable on mobile) -->
          <div class="mt-4 sm:mt-5 pt-3 border-t border-slate-200 flex items-center space-x-1 overflow-x-auto scrollbar-none text-xs sm:text-sm -mx-4 px-4 sm:mx-0 sm:px-0">
            <a [routerLink]="['/r', repo.owner, repo.name]"
               [routerLinkActiveOptions]="{ exact: true }"
               routerLinkActive="bg-sky-50 text-sky-700 border-sky-200 font-semibold"
               class="whitespace-nowrap px-3 sm:px-3.5 py-1.5 rounded-lg border border-transparent text-slate-600 hover:text-slate-900 hover:bg-slate-50 transition">
              Code
            </a>
            <a [routerLink]="['/r', repo.owner, repo.name, 'pulls']"
               routerLinkActive="bg-sky-50 text-sky-700 border-sky-200 font-semibold"
               class="whitespace-nowrap px-3 sm:px-3.5 py-1.5 rounded-lg border border-transparent text-slate-600 hover:text-slate-900 hover:bg-slate-50 transition">
              Pull Requests
            </a>
            <a [routerLink]="['/r', repo.owner, repo.name, 'compare']"
               routerLinkActive="bg-sky-50 text-sky-700 border-sky-200 font-semibold"
               class="whitespace-nowrap px-3 sm:px-3.5 py-1.5 rounded-lg border border-transparent text-slate-600 hover:text-slate-900 hover:bg-slate-50 transition">
              Compare Branches
            </a>
            <a [routerLink]="['/r', repo.owner, repo.name, 'settings']"
               routerLinkActive="bg-sky-50 text-sky-700 border-sky-200 font-semibold"
               class="whitespace-nowrap px-3 sm:px-3.5 py-1.5 rounded-lg border border-transparent text-slate-600 hover:text-slate-900 hover:bg-slate-50 transition">
              Settings &amp; Governance
            </a>
          </div>
        </div>

        <router-outlet></router-outlet>
      </div>
      } @else {
        <div class="bg-white border border-slate-200 rounded-xl p-8 text-center text-sm text-slate-500">
          Loading repository...
        </div>
      }
    }
  `
})
export class RepoShellComponent implements OnInit {
  private readonly route = inject(ActivatedRoute);
  readonly ctx = inject(RepoContextService);
  readonly copied = signal<boolean>(false);
  readonly showIapModal = signal<boolean>(false);
  readonly copiedHelper = signal<boolean>(false);
  readonly copiedClone = signal<boolean>(false);
  readonly copiedRepoCfg = signal<boolean>(false);

  ngOnInit(): void {
    this.route.paramMap.subscribe((params) => {
      const owner = params.get('owner') || '';
      const repo = params.get('repo') || '';
      if (owner && repo) {
        this.ctx.loadRepository(owner, repo);
      }
    });
  }

  originUrl(): string {
    return typeof window !== 'undefined' ? window.location.origin : 'http://localhost:8084';
  }

  cloneUrl(owner: string, repo: string): string {
    return `${this.originUrl()}/git/${owner}/${repo}.git`;
  }

  credentialHelperCmd(): string {
    const origin = this.originUrl();
    return `git config --global credential."${origin}".helper '!f() { test "$1" = get && echo "username=oauth2" && echo "password=$(gcloud auth print-identity-token)"; }; f'`;
  }

  singleCloneCmd(owner: string, repo: string): string {
    const url = this.cloneUrl(owner, repo);
    return `git -c http.extraHeader="Authorization: Bearer $(gcloud auth print-identity-token)" clone ${url}`;
  }

  repoConfigCmd(): string {
    return `git config http.extraHeader "Authorization: Bearer $(gcloud auth print-identity-token)"`;
  }

  copyText(text: string, type: 'helper' | 'clone' | 'repoCfg'): void {
    if (typeof navigator !== 'undefined' && navigator.clipboard) {
      navigator.clipboard.writeText(text);
      if (type === 'helper') {
        this.copiedHelper.set(true);
        setTimeout(() => this.copiedHelper.set(false), 1800);
      } else if (type === 'clone') {
        this.copiedClone.set(true);
        setTimeout(() => this.copiedClone.set(false), 1800);
      } else if (type === 'repoCfg') {
        this.copiedRepoCfg.set(true);
        setTimeout(() => this.copiedRepoCfg.set(false), 1800);
      }
    }
  }

  copyCloneUrl(owner: string, repo: string): void {
    const url = this.cloneUrl(owner, repo);
    if (typeof navigator !== 'undefined' && navigator.clipboard) {
      navigator.clipboard.writeText(url);
      this.copied.set(true);
      setTimeout(() => this.copied.set(false), 1800);
    }
  }
}
