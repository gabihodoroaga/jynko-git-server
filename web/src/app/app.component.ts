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

          <button type="button"
                  commandfor="cli-mcp-dialog"
                  command="show-modal"
                  (click)="openModal(cliDialog)"
                  class="hidden md:inline-flex items-center space-x-1.5 px-2.5 py-1.5 rounded-md bg-slate-50 hover:bg-slate-100 text-slate-700 border border-slate-200 transition cursor-pointer">
            <span class="w-2 h-2 rounded-full bg-emerald-500"></span>
            <span class="code-font font-medium">/mcp &amp; CLI Setup</span>
          </button>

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

    <footer class="border-t border-slate-200 bg-white py-4 mt-12">
      <div class="max-w-7xl mx-auto px-4 sm:px-6 lg:px-8 flex flex-col sm:flex-row items-center justify-between text-xs text-slate-500 gap-2">
        <div>Serverless Bare-Git Engine • Cloud Run + GCS Packfiles + Firestore Atomic Refs</div>
        <div class="code-font text-slate-600">Smart HTTP: /git/&lt;owner&gt;/&lt;repo&gt;.git • MCP Server: /mcp</div>
      </div>
    </footer>

    <!-- Declarative Native <dialog> Modal for CLI & MCP Setup -->
    <dialog #cliDialog id="cli-mcp-dialog" closedby="any"
            class="rounded-xl border border-slate-200 bg-white p-0 shadow-xl max-w-2xl w-full text-slate-900">
      <div class="px-6 py-4 border-b border-slate-200 flex items-center justify-between bg-slate-50">
        <div>
          <h3 class="text-sm font-semibold text-slate-900">Git CLI Credential Helper &amp; Built-in MCP Server</h3>
          <p class="text-xs text-slate-500 mt-0.5">Authenticate seamlessly with Google Cloud IAP or local dev mode</p>
        </div>
        <button type="button"
                commandfor="cli-mcp-dialog"
                command="close"
                (click)="cliDialog.close()"
                class="text-slate-400 hover:text-slate-700 text-sm px-2 py-1 rounded hover:bg-slate-200/60 transition cursor-pointer">
          ✕
        </button>
      </div>
      <div class="p-6 space-y-4 text-xs">
        <div>
          <div class="font-semibold text-slate-800 mb-1">1. Local Development Clone &amp; Push (Port 8084)</div>
          <pre class="code-font bg-slate-900 text-slate-100 p-3 rounded-lg overflow-x-auto">git clone {{ origin }}/git/&lt;owner&gt;/&lt;repo&gt;.git</pre>
        </div>
        <div>
          <div class="font-semibold text-slate-800 mb-1">2. Zero-Script IAP Credential Helper (Cloud Run Production)</div>
          <pre class="code-font bg-slate-900 text-slate-100 p-3 rounded-lg overflow-x-auto">git config --global credential."{{ origin }}".helper \\
  '!f() &#123; test "$1" = get &amp;&amp; echo "username=oauth2" &amp;&amp; echo "password=$(gcloud auth print-identity-token --audiences=$IAP_CLIENT_ID)"; &#125;; f'</pre>
        </div>
        <div>
          <div class="font-semibold text-slate-800 mb-1">3. Built-in Model Context Protocol (<span class="code-font">/mcp</span>) Endpoint</div>
          <p class="text-slate-600 mb-1.5">Connect Claude Code, Cursor, Gemini CLI, or Antigravity directly to the Streamable HTTP MCP endpoint:</p>
          <pre class="code-font bg-slate-900 text-slate-100 p-3 rounded-lg overflow-x-auto">POST {{ origin }}/mcp   (JSON-RPC 2.0 — 14 Git, PR &amp; CSR tools exposed)</pre>
        </div>
      </div>
      <div class="px-6 py-3 bg-slate-50 border-t border-slate-200 flex justify-end">
        <button type="button"
                commandfor="cli-mcp-dialog"
                command="close"
                (click)="cliDialog.close()"
                class="px-4 py-1.5 rounded-lg bg-slate-900 text-white text-xs font-medium hover:bg-slate-800 transition cursor-pointer">
          Done
        </button>
      </div>
    </dialog>
  `
})
export class AppComponent implements OnInit {
  private readonly api = inject(ApiService);
  readonly user = signal<UserMe | null>(null);
  readonly origin = typeof window !== 'undefined' ? window.location.origin : 'http://localhost:8084';

  ngOnInit(): void {
    this.api.getMe().subscribe({
      next: (me) => this.user.set(me)
    });
  }

  openModal(dialog: HTMLDialogElement): void {
    if (!dialog.open) {
      dialog.showModal();
    }
  }
}
