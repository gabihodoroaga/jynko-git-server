import { Component, OnInit, inject, signal } from '@angular/core';
import { CommonModule } from '@angular/common';
import { FormsModule } from '@angular/forms';
import { Router, RouterLink } from '@angular/router';
import { ApiService } from '../../core/services/api.service';
import { YokoIconComponent } from '../../shared/ui/yoko-icon.component';

@Component({
  selector: 'app-repo-create',
  standalone: true,
  imports: [CommonModule, FormsModule, RouterLink, YokoIconComponent],
  template: `
    <div class="max-w-2xl mx-auto space-y-5">
      <!-- Breadcrumb / Back Link -->
      <div>
        <a routerLink="/" class="inline-flex items-center space-x-1.5 text-xs font-medium text-ink-3 hover:text-ink-1 transition">
          <app-yoko-icon name="arrowLeft" [size]="16"></app-yoko-icon>
          <span>Back to repositories</span>
        </a>
      </div>

      <!-- Main Creation Container -->
      <div class="bg-white border border-line rounded-lg p-6 sm:p-8 space-y-6">
        <div class="border-b border-line-soft pb-4">
          <h1 class="text-xl font-semibold text-ink-1">Create a new repository</h1>
          <p class="text-xs text-ink-2 mt-1">
            A repository contains all project files, revisions, commit history, and branches. Backed atomically by Google Cloud Storage and Firestore.
          </p>
        </div>

        @if (createError()) {
          <div class="p-3 rounded-md bg-[#FFF5F5] border border-[#FAD1D1] text-xs text-[#C92A2A] flex items-start space-x-2">
            <app-yoko-icon name="cross" [size]="16" class="mt-0.5 text-[#C92A2A]"></app-yoko-icon>
            <div class="flex-1">{{ createError() }}</div>
          </div>
        }

        <form (ngSubmit)="onSubmit()" class="space-y-5 text-sm">
          <!-- Owner & Repo Name -->
          <div class="grid grid-cols-1 sm:grid-cols-3 gap-4 items-end">
            <div>
              <label class="block text-xs font-semibold text-ink-1 mb-1.5">Owner / namespace</label>
              <input type="text"
                     name="owner"
                     [(ngModel)]="owner"
                     required
                     placeholder="owner"
                     class="e-input font-medium" />
            </div>

            <div class="sm:col-span-2">
              <label class="block text-xs font-semibold text-ink-1 mb-1.5">
                Repository name <span class="text-[#C92A2A]">*</span>
              </label>
              <input type="text"
                     name="name"
                     [(ngModel)]="name"
                     required
                     placeholder="e.g. backend-api"
                     class="e-input font-medium" />
            </div>
          </div>

          <!-- Live Preview URL -->
          @if (name.trim()) {
            <div class="text-xs text-ink-2 bg-surface-sub border border-line-soft rounded-md px-3 py-2 flex items-center space-x-1.5 overflow-x-auto">
              <span class="text-ink-3 font-medium">Clone URL will be:</span>
              <code class="font-mono text-accent-hover font-medium select-all">{{ previewUrl() }}</code>
            </div>
          }

          <!-- Description -->
          <div>
            <label class="block text-xs font-semibold text-ink-1 mb-1.5">
              Description <span class="text-ink-3 font-normal">(optional)</span>
            </label>
            <input type="text"
                   name="description"
                   [(ngModel)]="description"
                   placeholder="Short summary of this repository's purpose"
                   class="e-input" />
          </div>

          <!-- Visibility Radio Cards -->
          <div class="space-y-2 pt-2 border-t border-line-soft">
            <label class="block text-xs font-semibold text-ink-1">Visibility</label>

            <!-- Private Option -->
            <label class="flex items-start p-3.5 rounded-md border cursor-pointer transition"
                   [class]="visibility === 'private' ? 'bg-accent-wash border-accent-line' : 'bg-white border-line hover:bg-surface-sub'">
              <input type="radio"
                     name="visibility"
                     value="private"
                     [(ngModel)]="visibility"
                     class="mt-1" />
              <div class="ml-3 space-y-0.5">
                <div class="flex items-center space-x-2">
                  <span class="text-sm font-semibold text-ink-1">Private</span>
                  <span class="e-pill e-pill-neutral text-[11px]">Default</span>
                </div>
                <p class="text-xs text-ink-2">
                  You choose who can see and commit to this repository. Collaborators can be managed in repository settings.
                </p>
              </div>
            </label>

            <!-- Internal Option -->
            <label class="flex items-start p-3.5 rounded-md border cursor-pointer transition"
                   [class]="visibility === 'internal' ? 'bg-accent-wash border-accent-line' : 'bg-white border-line hover:bg-surface-sub'">
              <input type="radio"
                     name="visibility"
                     value="internal"
                     [(ngModel)]="visibility"
                     class="mt-1" />
              <div class="ml-3 space-y-0.5">
                <div class="flex items-center space-x-2">
                  <span class="text-sm font-semibold text-ink-1">Internal</span>
                  <span class="e-pill e-pill-accent text-[11px]">Organization</span>
                </div>
                <p class="text-xs text-ink-2">
                  All users authenticated through Google Cloud IAP can view and clone this repository.
                </p>
              </div>
            </label>
          </div>

          <!-- Action Buttons -->
          <div class="pt-4 border-t border-line-soft flex items-center justify-between gap-3">
            <a routerLink="/" class="e-btn e-btn-outline text-xs">
              Cancel
            </a>
            <button type="submit"
                    [disabled]="creating() || !name.trim()"
                    class="e-btn e-btn-primary text-xs">
              @if (creating()) {
                <svg class="animate-spin -ml-0.5 mr-1 h-3.5 w-3.5 text-white" fill="none" viewBox="0 0 24 24">
                  <circle class="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" stroke-width="4"></circle>
                  <path class="opacity-75" fill="currentColor" d="M4 12a8 8 0 018-8v8H4z"></path>
                </svg>
                <span>Creating repository…</span>
              } @else {
                <app-yoko-icon name="plus" [size]="16"></app-yoko-icon>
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
