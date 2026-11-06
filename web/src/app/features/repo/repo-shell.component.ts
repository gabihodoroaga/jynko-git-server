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
        <div class="bg-white border border-slate-200 rounded-xl p-5 shadow-xs">
          <div class="flex flex-col lg:flex-row lg:items-center justify-between gap-4">
            <div class="space-y-1">
              <div class="flex items-center flex-wrap gap-2">
                <a [routerLink]="['/r', repo.owner, repo.name]" class="text-xl font-bold text-slate-900 hover:text-sky-600 transition">
                  {{ repo.owner }} <span class="text-slate-400 font-normal">/</span> {{ repo.name }}
                </a>
                <span class="px-2.5 py-0.5 text-xs rounded-full border font-medium"
                      [class]="repo.visibility === 'internal' ? 'bg-sky-50 text-sky-700 border-sky-200' : 'bg-slate-100 text-slate-700 border-slate-200'">
                  {{ repo.visibility }}
                </span>
                <span class="px-2 py-0.5 text-[11px] rounded-full bg-emerald-50 text-emerald-700 border border-emerald-200 font-medium">
                  Role: {{ ctx.role() }}
                </span>
                @if (repo.csrRepoName) {
                  <span class="px-2.5 py-0.5 text-xs rounded-full bg-amber-50 text-amber-800 border border-amber-200 font-medium">
                    CSR Mirror: {{ repo.csrProject }}/{{ repo.csrRepoName }}
                  </span>
                }
              </div>
              @if (repo.description) {
                <p class="text-sm text-slate-600">{{ repo.description }}</p>
              }
            </div>

            <!-- Copyable Smart HTTP Clone URL -->
            <div class="flex items-center space-x-2 bg-slate-50 border border-slate-200 rounded-lg px-3 py-1.5 text-xs">
              <span class="text-slate-500 font-medium">HTTP</span>
              <code class="code-font text-slate-800 select-all">{{ cloneUrl(repo.owner, repo.name) }}</code>
              <button type="button" (click)="copyCloneUrl(repo.owner, repo.name)"
                      class="px-2 py-0.5 rounded bg-white hover:bg-slate-100 text-slate-700 border border-slate-200 font-medium transition cursor-pointer">
                {{ copied() ? 'Copied!' : 'Copy' }}
              </button>
            </div>
          </div>

          <!-- Instant Sub-Navigation Tabs -->
          <div class="mt-5 pt-3 border-t border-slate-200 flex items-center space-x-1 overflow-x-auto text-sm">
            <a [routerLink]="['/r', repo.owner, repo.name]"
               [routerLinkActiveOptions]="{ exact: true }"
               routerLinkActive="bg-sky-50 text-sky-700 border-sky-200 font-semibold"
               class="px-3.5 py-1.5 rounded-lg border border-transparent text-slate-600 hover:text-slate-900 hover:bg-slate-50 transition">
              Code
            </a>
            <a [routerLink]="['/r', repo.owner, repo.name, 'pulls']"
               routerLinkActive="bg-sky-50 text-sky-700 border-sky-200 font-semibold"
               class="px-3.5 py-1.5 rounded-lg border border-transparent text-slate-600 hover:text-slate-900 hover:bg-slate-50 transition">
              Pull Requests
            </a>
            <a [routerLink]="['/r', repo.owner, repo.name, 'compare']"
               routerLinkActive="bg-sky-50 text-sky-700 border-sky-200 font-semibold"
               class="px-3.5 py-1.5 rounded-lg border border-transparent text-slate-600 hover:text-slate-900 hover:bg-slate-50 transition">
              Compare Branches
            </a>
            <a [routerLink]="['/r', repo.owner, repo.name, 'settings']"
               routerLinkActive="bg-sky-50 text-sky-700 border-sky-200 font-semibold"
               class="px-3.5 py-1.5 rounded-lg border border-transparent text-slate-600 hover:text-slate-900 hover:bg-slate-50 transition">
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

  ngOnInit(): void {
    this.route.paramMap.subscribe((params) => {
      const owner = params.get('owner') || '';
      const repo = params.get('repo') || '';
      if (owner && repo) {
        this.ctx.loadRepository(owner, repo);
      }
    });
  }

  cloneUrl(owner: string, repo: string): string {
    const origin = typeof window !== 'undefined' ? window.location.origin : 'http://localhost:8084';
    return `${origin}/git/${owner}/${repo}.git`;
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
