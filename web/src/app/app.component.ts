import { Component, OnInit, inject, signal } from '@angular/core';
import { RouterLink, RouterLinkActive, RouterOutlet } from '@angular/router';
import { ApiService } from './core/services/api.service';
import { UserMe } from './core/models/api.models';

@Component({
  selector: 'app-root',
  standalone: true,
  imports: [RouterOutlet, RouterLink, RouterLinkActive],
  template: `
    <header class="border-b border-slate-200 bg-white sticky top-0 z-30 shadow-xs">
      <div class="max-w-7xl mx-auto px-4 sm:px-6 lg:px-8 h-14 flex items-center justify-between gap-4">
        <div class="flex items-center space-x-6">
          <a routerLink="/" class="flex items-center space-x-2.5 text-slate-900 font-semibold text-base tracking-tight hover:text-sky-600 transition">
            <span class="inline-flex items-center justify-center w-8 h-8 rounded-lg bg-sky-50 border border-sky-200 text-sky-600">
              <svg class="w-5 h-5" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2"
                  d="M8 9l3 3-3 3m5 0h3M5 20h14a2 2 0 002-2V6a2 2 0 00-2-2H5a2 2 0 00-2 2v12a2 2 0 002 2z"></path>
              </svg>
            </span>
            <span>jynko Git Server</span>
          </a>
          <nav class="hidden sm:flex items-center space-x-1 text-sm">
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

        <div class="flex items-center space-x-3 text-xs">
          <a routerLink="/new"
             class="inline-flex items-center space-x-1.5 px-3 py-1.5 rounded-lg bg-emerald-600 hover:bg-emerald-500 text-white font-semibold shadow-xs transition cursor-pointer">
            <svg class="w-3.5 h-3.5" fill="none" stroke="currentColor" viewBox="0 0 24 24">
              <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2.5" d="M12 4v16m8-8H4"></path>
            </svg>
            <span>New Repository</span>
          </a>

          @if (user(); as me) {
            <div class="flex items-center space-x-2 px-3 py-1.5 rounded-full bg-slate-100 border border-slate-200 text-slate-700">
              <span class="w-2 h-2 rounded-full bg-sky-500"></span>
              <span class="font-medium">{{ me.email }}</span>
            </div>
          }
        </div>
      </div>
    </header>

    <main class="flex-1 max-w-7xl w-full mx-auto px-4 sm:px-6 lg:px-8 py-6">
      <router-outlet></router-outlet>
    </main>
  `
})
export class AppComponent implements OnInit {
  private readonly api = inject(ApiService);
  readonly user = signal<UserMe | null>(null);

  ngOnInit(): void {
    this.api.getMe().subscribe({
      next: (me) => this.user.set(me)
    });
  }
}
