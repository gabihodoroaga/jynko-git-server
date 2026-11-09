import { Component, OnInit, inject, signal } from '@angular/core';
import { CommonModule } from '@angular/common';
import { FormsModule } from '@angular/forms';
import { Router, RouterLink } from '@angular/router';
import { ApiService } from '../../core/services/api.service';

@Component({
  selector: 'app-repo-create',
  standalone: true,
  imports: [CommonModule, FormsModule, RouterLink],
  template: `
    <div class="max-w-2xl mx-auto space-y-6">
      <!-- Breadcrumb / Back Link -->
      <div>
        <a routerLink="/" class="inline-flex items-center space-x-1.5 text-xs font-medium text-slate-500 hover:text-slate-800 transition">
          <svg class="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
            <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M10 19l-7-7m0 0l7-7m-7 7h18"></path>
          </svg>
          <span>Back to repositories</span>
        </a>
      </div>

      <!-- Main Creation Card -->
      <div class="bg-white border border-slate-200 rounded-2xl p-6 sm:p-8 shadow-xs space-y-6">
        <div class="border-b border-slate-200 pb-4">
          <h1 class="text-xl font-bold text-slate-900">Create a new repository</h1>
          <p class="text-xs text-slate-500 mt-1">
            A repository contains all project files, revisions, commit history, and branches. Backed atomically by Google Cloud Storage and Firestore.
          </p>
        </div>

        @if (createError()) {
          <div class="p-3 rounded-xl bg-rose-50 border border-rose-200 text-xs text-rose-700 flex items-start space-x-2">
            <span class="text-rose-500 font-bold">✕</span>
            <div class="flex-1">{{ createError() }}</div>
          </div>
        }

        <form (ngSubmit)="onSubmit()" class="space-y-5 text-sm">
          <!-- Owner & Repo Name (GitHub-style paired inputs) -->
          <div class="grid grid-cols-1 sm:grid-cols-3 gap-4 items-end">
            <div>
              <label class="block text-xs font-semibold text-slate-700 mb-1.5">Owner / Namespace</label>
              <input type="text"
                     name="owner"
                     [(ngModel)]="owner"
                     required
                     placeholder="owner"
                     class="w-full px-3 py-2 rounded-lg bg-white border border-slate-300 text-slate-900 text-sm focus:outline-none focus:border-sky-500 font-medium" />
            </div>

            <div class="sm:col-span-2">
              <label class="block text-xs font-semibold text-slate-700 mb-1.5">
                Repository name <span class="text-rose-500">*</span>
              </label>
              <input type="text"
                     name="name"
                     [(ngModel)]="name"
                     required
                     placeholder="e.g. backend-api"
                     class="w-full px-3 py-2 rounded-lg bg-white border border-slate-300 text-slate-900 text-sm focus:outline-none focus:border-sky-500 font-medium" />
            </div>
          </div>

          <!-- Live Preview URL -->
          @if (name.trim()) {
            <div class="text-[11px] text-slate-500 bg-slate-50 border border-slate-200 rounded-lg px-3 py-2 flex items-center space-x-1.5 overflow-x-auto">
              <span class="text-slate-400 font-medium">Clone URL will be:</span>
              <code class="code-font text-sky-700 font-medium select-all">{{ previewUrl() }}</code>
            </div>
          }

          <!-- Description -->
          <div>
            <label class="block text-xs font-semibold text-slate-700 mb-1.5">
              Description <span class="text-slate-400 font-normal">(optional)</span>
            </label>
            <input type="text"
                   name="description"
                   [(ngModel)]="description"
                   placeholder="Short summary of this repository's purpose"
                   class="w-full px-3 py-2 rounded-lg bg-white border border-slate-300 text-slate-900 text-sm focus:outline-none focus:border-sky-500" />
          </div>

          <!-- Visibility Radio Cards -->
          <div class="space-y-2 pt-2 border-t border-slate-100">
            <label class="block text-xs font-semibold text-slate-700">Visibility</label>

            <!-- Private Option -->
            <label class="flex items-start p-3.5 rounded-xl border cursor-pointer transition"
                   [class]="visibility === 'private' ? 'bg-sky-50/50 border-sky-300 shadow-2xs' : 'bg-white border-slate-200 hover:bg-slate-50'">
              <input type="radio"
                     name="visibility"
                     value="private"
                     [(ngModel)]="visibility"
                     class="mt-1 text-sky-600 focus:ring-sky-500" />
              <div class="ml-3 space-y-0.5">
                <div class="flex items-center space-x-2">
                  <span class="text-sm font-semibold text-slate-900">Private</span>
                  <span class="px-2 py-0.5 text-[10px] rounded-full bg-slate-100 text-slate-700 font-medium">Default</span>
                </div>
                <p class="text-xs text-slate-500">
                  You choose who can see and commit to this repository. Collaborators can be managed in repository settings.
                </p>
              </div>
            </label>

            <!-- Internal Option -->
            <label class="flex items-start p-3.5 rounded-xl border cursor-pointer transition"
                   [class]="visibility === 'internal' ? 'bg-sky-50/50 border-sky-300 shadow-2xs' : 'bg-white border-slate-200 hover:bg-slate-50'">
              <input type="radio"
                     name="visibility"
                     value="internal"
                     [(ngModel)]="visibility"
                     class="mt-1 text-sky-600 focus:ring-sky-500" />
              <div class="ml-3 space-y-0.5">
                <div class="flex items-center space-x-2">
                  <span class="text-sm font-semibold text-slate-900">Internal</span>
                  <span class="px-2 py-0.5 text-[10px] rounded-full bg-sky-100 text-sky-800 font-medium">Organization</span>
                </div>
                <p class="text-xs text-slate-500">
                  All users authenticated through Google Cloud IAP can view and clone this repository.
                </p>
              </div>
            </label>
          </div>

          <!-- Action Buttons -->
          <div class="pt-4 border-t border-slate-200 flex items-center justify-between gap-3">
            <a routerLink="/"
               class="px-4 py-2 rounded-lg border border-slate-300 text-slate-700 hover:bg-slate-50 font-medium text-xs transition cursor-pointer">
              Cancel
            </a>
            <button type="submit"
                    [disabled]="creating() || !name.trim()"
                    class="px-5 py-2 rounded-lg bg-emerald-600 hover:bg-emerald-500 disabled:opacity-50 text-white font-semibold text-xs transition shadow-xs cursor-pointer inline-flex items-center space-x-1.5">
              @if (creating()) {
                <svg class="animate-spin -ml-1 mr-2 h-3.5 w-3.5 text-white" fill="none" viewBox="0 0 24 24">
                  <circle class="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" stroke-width="4"></circle>
                  <path class="opacity-75" fill="currentColor" d="M4 12a8 8 0 018-8v8H4z"></path>
                </svg>
                <span>Creating repository...</span>
              } @else {
                <svg class="w-3.5 h-3.5" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                  <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M12 4v16m8-8H4"></path>
                </svg>
                <span>Create repository</span>
              }
            </button>
          </div>
        </form>
      </div>
    </div>
  `
})
export class RepoCreateComponent implements OnInit {
  private readonly api = inject(ApiService);
  private readonly router = inject(Router);

  owner = 'dev';
  name = '';
  description = '';
  visibility: 'private' | 'internal' = 'private';

  readonly creating = signal<boolean>(false);
  readonly createError = signal<string>('');

  ngOnInit(): void {
    this.api.getMe().subscribe({
      next: (me) => {
        if (me.defaultOwner) {
          this.owner = me.defaultOwner;
        }
      }
    });
  }

  previewUrl(): string {
    const origin = typeof window !== 'undefined' ? window.location.origin : 'http://localhost:8084';
    const o = this.owner.trim() || 'owner';
    const n = this.name.trim() || 'repo';
    return `${origin}/git/${o}/${n}.git`;
  }

  onSubmit(): void {
    const o = this.owner.trim();
    const n = this.name.trim();
    if (!o || !n) {
      this.createError.set('Owner and repository name are required.');
      return;
    }

    this.creating.set(true);
    this.createError.set('');

    this.api.createRepo({
      owner: o,
      name: n,
      description: this.description.trim(),
      visibility: this.visibility
    }).subscribe({
      next: (created) => {
        this.creating.set(false);
        this.router.navigate(['/r', created.owner, created.name]);
      },
      error: (err) => {
        this.creating.set(false);
        this.createError.set(err?.error?.error || 'Failed to create repository');
      }
    });
  }
}
