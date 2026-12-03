import { Component, ElementRef, ViewChild, inject, signal } from '@angular/core';
import { AuthService } from '../../core/services/auth.service';
import { YokoIconComponent } from '../ui/yoko-icon.component';
import { personLabel } from '../utils/person';

/** Max display name length (matches the server's `pr.MaxDisplayNameLength`). */
export const DISPLAY_NAME_MAX_LENGTH = 100;

/**
 * GITS-32: lets the signed-in user set the display name shown as "Name <email>" on pull requests,
 * reviews, comments and merge commits. IAP only provides an email, so the name is user-provided.
 */
@Component({
  selector: 'app-display-name-dialog',
  standalone: true,
  imports: [YokoIconComponent],
  template: `
    <dialog #dialog
            aria-labelledby="display-name-dialog-title"
            (click)="onBackdropClick($event)"
            data-testid="display-name-dialog"
            class="m-auto rounded-lg border border-line max-w-md w-[calc(100%-2rem)] p-0 bg-white text-ink-1 overflow-hidden">
      <div class="px-5 py-3.5 bg-surface-sub border-b border-line-soft flex items-center justify-between gap-3">
        <div class="flex items-center space-x-2.5">
          <app-yoko-icon name="user" [size]="16" class="text-ink-2"></app-yoko-icon>
          <h2 id="display-name-dialog-title" class="text-sm font-semibold text-ink-1">Display name</h2>
        </div>
        <button type="button"
                (click)="close()"
                aria-label="Close display name dialog"
                class="min-h-8 min-w-8 text-ink-3 hover:text-ink-1 p-1 rounded-md hover:bg-surface-chip transition cursor-pointer inline-flex items-center justify-center">
          <app-yoko-icon name="cross" [size]="16"></app-yoko-icon>
        </button>
      </div>

      <form (submit)="save($event)" novalidate class="p-5 space-y-4">
        <div class="space-y-1">
          <label for="display-name-input" class="block text-xs font-semibold text-ink-1">Name</label>
          <p id="display-name-hint" class="text-[11px] text-ink-3">
            Shown as <span class="font-mono text-ink-2" data-testid="display-name-preview">{{ preview() }}</span> on pull requests, reviews, comments and merge commits.
          </p>
          <input #input
                 id="display-name-input"
                 name="name"
                 type="text"
                 autocomplete="name"
                 enterkeyhint="done"
                 [attr.maxlength]="maxLength"
                 placeholder="Your name"
                 [value]="draft()"
                 (input)="draft.set($any($event.target).value); error.set('')"
                 [attr.aria-invalid]="error() ? 'true' : null"
                 [attr.aria-describedby]="error() ? 'display-name-hint display-name-error' : 'display-name-hint'"
                 class="e-input">
          @if (error(); as err) {
            <p id="display-name-error" role="alert" class="text-xs font-medium text-[#C92A2A] pt-0.5">{{ err }}</p>
          }
        </div>
        <div class="flex items-center justify-end gap-2">
          <button type="button" (click)="close()" class="e-btn e-btn-outline text-xs">Cancel</button>
          <button type="submit" [disabled]="saving()" class="e-btn e-btn-primary text-xs">
            {{ saving() ? 'Saving…' : 'Save' }}
          </button>
        </div>
      </form>
    </dialog>
  `
})
export class DisplayNameDialogComponent {
  private readonly auth = inject(AuthService);

  @ViewChild('dialog') private dialogRef?: ElementRef<HTMLDialogElement>;
  @ViewChild('input') private inputRef?: ElementRef<HTMLInputElement>;

  readonly maxLength = DISPLAY_NAME_MAX_LENGTH;
  readonly draft = signal<string>('');
  readonly error = signal<string>('');
  readonly saving = signal<boolean>(false);

  preview(): string {
    return personLabel(this.draft(), this.auth.user()?.email) || 'your email';
  }

  open(): void {
    this.draft.set(this.auth.user()?.name ?? '');
    this.error.set('');
    const dlg = this.dialogRef?.nativeElement;
    if (dlg && !dlg.open) {
      dlg.showModal();
      setTimeout(() => this.inputRef?.nativeElement.focus(), 0);
    }
  }

  close(): void {
    const dlg = this.dialogRef?.nativeElement;
    if (dlg?.open) {
      dlg.close();
    }
  }

  onBackdropClick(event: MouseEvent): void {
    if (event.target === this.dialogRef?.nativeElement) {
      this.close();
    }
  }

  save(event: Event): void {
    event.preventDefault();
    const name = this.draft().trim();
    if (name.length > DISPLAY_NAME_MAX_LENGTH) {
      this.error.set(`Use at most ${DISPLAY_NAME_MAX_LENGTH} characters.`);
      return;
    }
    this.saving.set(true);
    this.auth.updateDisplayName(name).subscribe({
      next: () => {
        this.saving.set(false);
        this.close();
      },
      error: () => {
        this.saving.set(false);
        this.error.set('Could not save your display name. Try again.');
        this.inputRef?.nativeElement.focus();
      }
    });
  }
}
