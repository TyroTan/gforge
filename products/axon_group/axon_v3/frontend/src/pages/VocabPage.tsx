import { useEffect, useState } from 'react'
import { useParams, Link } from 'react-router-dom'
import { api } from '@/api/client'
import type { VocabTerm } from '@/api/types'
import { buttonVariants } from '@/components/ui/button'
import { Card, CardContent, CardHeader } from '@/components/ui/card'
import { Badge } from '@/components/ui/badge'
import { cn } from '@/lib/utils'

const MAX_TERMS = 5

function TermCard({ term, index }: { term: VocabTerm; index: number }) {
  const [revealed, setRevealed] = useState(false)
  const [result, setResult] = useState<'known' | 'unknown' | null>(null)

  function mark(r: 'known' | 'unknown') {
    setResult(r)
    setRevealed(true)
  }

  return (
    <Card className={cn(
      'transition-colors',
      result === 'known' && 'border-green-500/40 bg-green-500/5',
      result === 'unknown' && 'border-rose-500/40 bg-rose-500/5',
    )}>
      <CardHeader className='pb-2 flex-row items-start gap-3'>
        <span className='text-xs font-mono text-muted-foreground pt-0.5 w-6 shrink-0'>
          {index + 1}.
        </span>
        <div className='flex-1 min-w-0 space-y-1'>
          <p className='text-sm font-semibold'>{term.term}</p>
          <Badge variant='outline' className='text-[10px]'>L1 Vocabulary</Badge>
        </div>
      </CardHeader>
      <CardContent className='space-y-3 pb-4'>
        {!revealed ? (
          <div className='flex gap-2'>
            <button
              onClick={() => setRevealed(true)}
              className={cn(buttonVariants({ variant: 'outline', size: 'sm' }), 'text-xs')}
            >
              Reveal definition
            </button>
          </div>
        ) : (
          <>
            <p className='text-sm text-muted-foreground leading-relaxed'>{term.definition}</p>
            {result === null && (
              <div className='flex gap-2 pt-1'>
                <button
                  onClick={() => mark('known')}
                  className={cn(buttonVariants({ size: 'sm' }), 'text-xs bg-green-600 hover:bg-green-700')}
                >
                  I knew this
                </button>
                <button
                  onClick={() => mark('unknown')}
                  className={cn(buttonVariants({ variant: 'outline', size: 'sm' }), 'text-xs border-rose-400 text-rose-600')}
                >
                  I didn't know this
                </button>
              </div>
            )}
            {result !== null && (
              <p className={cn(
                'text-xs font-medium',
                result === 'known' ? 'text-green-600' : 'text-rose-600',
              )}>
                {result === 'known' ? 'Marked as known' : 'Flagged for review'}
              </p>
            )}
          </>
        )}
      </CardContent>
    </Card>
  )
}

export function VocabPage() {
  const { trackId, sessionNum } = useParams<{ trackId: string; sessionNum: string }>()
  const num = Number(sessionNum)

  const [terms, setTerms] = useState<VocabTerm[] | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)

  useEffect(() => {
    if (!trackId || !num) return
    api.getVocabTerms(trackId, num)
      .then(res => setTerms(res.terms.slice(0, MAX_TERMS)))
      .catch(e => setError(String(e)))
      .finally(() => setLoading(false))
  }, [trackId, num])

  const sessionPath = `/tracks/${trackId}/sessions/${sessionNum}`

  return (
    <div className='max-w-2xl mx-auto px-4 py-6 space-y-6'>
      <div className='flex items-center justify-between'>
        <div>
          <h1 className='text-lg font-semibold'>Vocabulary Check</h1>
          <p className='text-xs text-muted-foreground mt-0.5'>
            Session {sessionNum} · {trackId}
          </p>
        </div>
        <Link
          to={sessionPath}
          className={cn(buttonVariants({ variant: 'ghost', size: 'sm' }), 'text-xs')}
        >
          Back to session
        </Link>
      </div>

      {loading && (
        <div className='space-y-3'>
          {[1, 2, 3].map(n => (
            <div key={n} className='h-24 rounded-lg bg-muted/40 animate-pulse' />
          ))}
        </div>
      )}

      {error && (
        <p className='text-xs text-destructive border border-destructive/30 rounded p-3'>{error}</p>
      )}

      {!loading && !error && terms !== null && terms.length === 0 && (
        <Card>
          <CardContent className='py-10 flex flex-col items-center gap-3'>
            <p className='text-sm text-muted-foreground text-center'>
              No vocabulary terms yet.
            </p>
            <p className='text-xs text-muted-foreground text-center max-w-sm'>
              Run "Generate + Horizon" from the session page (developer mode) to extract terms
              from the full question set.
            </p>
            <Link to={sessionPath} className={cn(buttonVariants({ size: 'sm' }), 'mt-1')}>
              Go to session
            </Link>
          </CardContent>
        </Card>
      )}

      {!loading && terms && terms.length > 0 && (
        <>
          <p className='text-xs text-muted-foreground'>
            {terms.length} term{terms.length !== 1 ? 's' : ''} to review · try to recall the
            definition before revealing
          </p>
          <div className='space-y-3'>
            {terms.map((t, i) => (
              <TermCard key={t.term} term={t} index={i} />
            ))}
          </div>
          <div className='pt-2 flex justify-center'>
            <Link
              to={sessionPath}
              className={cn(buttonVariants({ size: 'sm' }))}
            >
              Continue to session questions
            </Link>
          </div>
        </>
      )}
    </div>
  )
}
