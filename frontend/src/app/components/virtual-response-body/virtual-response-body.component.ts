import { Component, Pipe, PipeTransform, input, computed, ViewChild, effect, untracked, signal, OnDestroy, ChangeDetectionStrategy, inject, ChangeDetectorRef, AfterViewInit } from '@angular/core';
import { CommonModule } from '@angular/common';
import { CdkVirtualScrollViewport, ScrollingModule } from '@angular/cdk/scrolling';
import { DomSanitizer, SafeHtml } from '@angular/platform-browser';
import { Subscription } from 'rxjs';
import { htmlToText, markHtml } from '../../utils/mark-text';
import { SyntaxHighlightWorkerService, HighlightResult } from '../../services/syntax-highlight-worker.service';

/** Renders a line's trusted markup with search matches marked. */
@Pipe({ name: 'markedLine', pure: true })
export class MarkedLinePipe implements PipeTransform {
  private readonly sanitizer = inject(DomSanitizer);
  transform(html: string, query: string): SafeHtml {
    return this.sanitizer.bypassSecurityTrustHtml(markHtml(html, query));
  }
}

interface HighlightedLine {
  lineNumber: number;
  /** Escaped HTML, possibly with highlighting spans. */
  content: string;
  continuation?: boolean;
}

@Component({
  selector: 'app-virtual-response-body',
  standalone: true,
  imports: [CommonModule, ScrollingModule, MarkedLinePipe],
  templateUrl: './virtual-response-body.component.html',
  styleUrls: ['./virtual-response-body.component.scss'],
  changeDetection: ChangeDetectionStrategy.OnPush
})
export class VirtualResponseBodyComponent implements OnDestroy, AfterViewInit {
  private highlightService = inject(SyntaxHighlightWorkerService);
  private cdr = inject(ChangeDetectorRef);
  
  body = input<string>('');
  /** Text to find; matches are marked. */
  query = input<string>('');
  /** Which of `matches` is the current one. */
  activeMatch = input<number>(0);

  /** Indexes of the lines that contain the query. */
  readonly matches = computed(() => {
    const needle = this.query().toLowerCase();
    if (!needle) return [];
    const found: number[] = [];
    this.lines().forEach((line, index) => {
      if (htmlToText(line.content).toLowerCase().includes(needle)) found.push(index);
    });
    return found;
  });
  readonly activeLine = computed(() => this.matches()[this.activeMatch()] ?? -1);
  
  @ViewChild(CdkVirtualScrollViewport) viewport?: CdkVirtualScrollViewport;
  
  lineHeight = 18;
  isProcessing = signal(false);
  
  private highlightResult = signal<HighlightResult | null>(null);
  private highlightSub?: Subscription;
  private viewportReady = false;
  
  lines = computed<HighlightedLine[]>(() => {
    const bodyText = this.body();
    if (!bodyText) return [];
    
    const result = this.highlightResult();
    
    if (result?.html && bodyText.length <= 500_000) {
      return this.splitHighlightedIntoLines(result.html, result.lineCount);
    }
    
    const lines: HighlightedLine[] = [];
    this.splitTextIntoLines(bodyText).forEach((line, index) => {
      // Virtual scrolling also needs bounded rows for minified JSON/downloads.
      let offset = 0;
      do {
        let end = Math.min(offset + 2000, line.length);
        const lastCodeUnit = line.charCodeAt(end - 1);
        if (end < line.length && lastCodeUnit >= 0xD800 && lastCodeUnit <= 0xDBFF) {
          end--;
        }
        lines.push({
          lineNumber: index + 1,
          continuation: offset > 0,
          content: this.escapeHtml(line.slice(offset, end))
        });
        offset = end;
      } while (offset < line.length);
    });
    return lines;
  });

  constructor() {
    effect(() => {
      const line = this.activeLine();
      if (line >= 0) this.viewport?.scrollToIndex(Math.max(0, line - 4), 'auto');
    });
    effect(() => {
      const bodyText = this.body();
      
      untracked(() => {
        if (this.highlightSub) {
          this.highlightSub.unsubscribe();
          this.highlightSub = undefined;
        }
        
        this.highlightResult.set(null);
      
        if (this.viewport) {
          this.viewport.scrollToIndex(0, 'auto');
        }
        
        if (!bodyText || bodyText.length > 500_000) {
          this.isProcessing.set(false);
          this.refreshViewport();
          return;
        }
      
        this.isProcessing.set(true);
        this.refreshViewport();
        
        this.highlightSub = this.highlightService.highlight(bodyText).subscribe({
          next: (result) => {
            if (result) {
              this.highlightResult.set(result);
            }
            this.isProcessing.set(false);
            this.refreshViewport();
          },
          error: () => {
            this.isProcessing.set(false);
            this.refreshViewport();
          }
        });
      });
    });
  }
  
  ngAfterViewInit(): void {
    this.viewportReady = true;
    setTimeout(() => this.refreshViewport(), 0);
  }
  
  ngOnDestroy(): void {
    if (this.highlightSub) {
      this.highlightSub.unsubscribe();
    }
  }
  
  private splitTextIntoLines(text: string): string[] {
    return text.split(/\r\n|\n|\r/);
  }

  private splitHighlightedIntoLines(highlightedHtml: string, workerLineCount?: number): HighlightedLine[] {
    const htmlLines = this.splitTextIntoLines(highlightedHtml);

    const count =
      typeof workerLineCount === 'number' && workerLineCount > 0
        ? workerLineCount
        : htmlLines.length;

    const effectiveLines =
      Math.abs(htmlLines.length - count) <= 1
        ? htmlLines
        : htmlLines;

    return effectiveLines.map((line, index) => ({
      lineNumber: index + 1,
      content: line
    }));
  }
  
  private escapeHtml(text: string): string {
    return text
      .replace(/&/g, '&amp;')
      .replace(/</g, '&lt;')
      .replace(/>/g, '&gt;');
  }
  
  trackByLineNumber(index: number, line: HighlightedLine): number {
    return index;
  }
  
  private refreshViewport(): void {
    this.cdr.markForCheck();
    
    if (this.viewportReady && this.viewport) {
      setTimeout(() => {
        this.viewport?.checkViewportSize();
      }, 0);
    }
  }
}
