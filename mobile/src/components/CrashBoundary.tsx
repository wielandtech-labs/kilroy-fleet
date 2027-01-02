// SPDX-License-Identifier: Apache-2.0
import { Component, type ReactNode } from 'react'
import { saveCrash } from '../crashes'
import { text } from '../text'
import { Button, Heading, Paragraph, Screen } from './ui'

/** Shows a page with a way to go on when something in it fails. Otherwise the app would close. */
export class CrashBoundary extends Component<{ children: ReactNode }, { failed: boolean }> {
  state = { failed: false }

  static getDerivedStateFromError() {
    return { failed: true }
  }

  componentDidCatch(error: unknown) {
    saveCrash(error)
  }

  render() {
    if (!this.state.failed) return this.props.children
    return (
      <Screen>
        <Heading>{text('crash.title')}</Heading>
        <Paragraph>{text('crash.text')}</Paragraph>
        <Button label={text('crash.again')} onPress={() => this.setState({ failed: false })} />
        <Paragraph quiet>{text('crash.reported')}</Paragraph>
      </Screen>
    )
  }
}
