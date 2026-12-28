// SPDX-License-Identifier: AGPL-3.0-or-later

// Form parts for react-hook-form: spread register() into a field, and pass on its error.
import { useId, type ComponentProps, type ReactNode, type SubmitEventHandler } from 'react'
import { errorText } from '../api/errors.ts'
import { t } from '../text/index.ts'

/** Checks for react-hook-form's `validate` that a required text is more than spaces. */
export function isFilled(value: string): true | string {
  return value.trim() !== '' || t('form.required')
}

interface FormProps {
  onSubmit: SubmitEventHandler<HTMLFormElement>
  /** The text of the button that sends the form. */
  submit: string
  busy: boolean
  /** Why the server refused the form, if it did. */
  error?: unknown
  /** More buttons, such as one that cancels. */
  actions?: ReactNode
  children: ReactNode
}

export function Form({ onSubmit, submit, busy, error, actions, children }: FormProps) {
  return (
    <form
      noValidate // the fields show their own messages
      onSubmit={(event) => {
        event.preventDefault()
        if (!busy) void onSubmit(event)
      }}
    >
      {error != null && <p className="form-error" role="alert">{errorText(error)}</p>}
      {children}
      <div className="buttons">
        {/* Not disabled while busy, because that would drop the keyboard's place. */}
        <button type="submit" className="primary" aria-disabled={busy}>{submit}</button>
        {actions}
      </div>
    </form>
  )
}

interface FieldProps {
  label: string
  hint?: string
  error?: string
}

/** Returns the attributes that tie a control to its label, hint and error. */
function useField({ hint, error }: FieldProps) {
  const id = useId()
  const describedBy = [hint && `${id}-hint`, error && `${id}-error`].filter(Boolean).join(' ')
  return { id, 'aria-invalid': error ? true : undefined, 'aria-describedby': describedBy || undefined }
}

function Field({ id, label, hint, error, children }: FieldProps & { id: string; children: ReactNode }) {
  return (
    <div className="field">
      <label htmlFor={id}>{label}</label>
      {hint && <p className="hint" id={`${id}-hint`}>{hint}</p>}
      {children}
      {error && <p className="field-error" id={`${id}-error`}>{error}</p>}
    </div>
  )
}

export function TextField({ label, hint, error, ...input }: FieldProps & ComponentProps<'input'>) {
  const attributes = useField({ label, hint, error })
  return (
    <Field id={attributes.id} label={label} hint={hint} error={error}>
      <input type="text" {...input} {...attributes} />
    </Field>
  )
}

export function TextAreaField({ label, hint, error, ...input }: FieldProps & ComponentProps<'textarea'>) {
  const attributes = useField({ label, hint, error })
  return (
    <Field id={attributes.id} label={label} hint={hint} error={error}>
      <textarea rows={4} {...input} {...attributes} />
    </Field>
  )
}

export interface Option {
  value: string
  label: string
}

export function SelectField({ label, hint, error, options, ...input }: FieldProps & { options: Option[] } & ComponentProps<'select'>) {
  const attributes = useField({ label, hint, error })
  return (
    <Field id={attributes.id} label={label} hint={hint} error={error}>
      <select {...input} {...attributes}>
        <option value="">{t('form.choose')}</option>
        {options.map((option) => <option key={option.value} value={option.value}>{option.label}</option>)}
      </select>
    </Field>
  )
}

export function CheckboxField({ label, hint, error, ...input }: FieldProps & ComponentProps<'input'>) {
  const attributes = useField({ label, hint, error })
  return (
    <div className="field checkbox">
      <input {...input} {...attributes} type="checkbox" />
      <label htmlFor={attributes.id}>{label}</label>
      {hint && <p className="hint" id={`${attributes.id}-hint`}>{hint}</p>}
      {error && <p className="field-error" id={`${attributes.id}-error`}>{error}</p>}
    </div>
  )
}

/** Checkboxes that together hold a list of values. */
export function CheckboxGroup({ label, hint, error, options, ...input }: FieldProps & { options: Option[] } & ComponentProps<'input'>) {
  const { id, ...attributes } = useField({ label, hint, error })
  return (
    <fieldset className="field" aria-describedby={attributes['aria-describedby']}>
      <legend>{label}</legend>
      {hint && <p className="hint" id={`${id}-hint`}>{hint}</p>}
      {options.map((option) => (
        <div className="checkbox" key={option.value}>
          <input {...input} id={`${id}-${option.value}`} type="checkbox" value={option.value} aria-invalid={attributes['aria-invalid']} />
          <label htmlFor={`${id}-${option.value}`}>{option.label}</label>
        </div>
      ))}
      {error && <p className="field-error" id={`${id}-error`}>{error}</p>}
    </fieldset>
  )
}

/** Choices of which exactly one counts, all in view. */
export function RadioGroup({ label, hint, error, options, ...input }: FieldProps & { options: Option[] } & ComponentProps<'input'>) {
  const { id, ...attributes } = useField({ label, hint, error })
  return (
    <fieldset className="field" aria-describedby={attributes['aria-describedby']}>
      <legend>{label}</legend>
      {hint && <p className="hint" id={`${id}-hint`}>{hint}</p>}
      {options.map((option) => (
        <div className="checkbox" key={option.value}>
          <input {...input} id={`${id}-${option.value}`} type="radio" value={option.value} />
          <label htmlFor={`${id}-${option.value}`}>{option.label}</label>
        </div>
      ))}
      {error && <p className="field-error" id={`${id}-error`}>{error}</p>}
    </fieldset>
  )
}
