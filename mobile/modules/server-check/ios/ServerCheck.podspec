# SPDX-License-Identifier: Apache-2.0
Pod::Spec.new do |s|
  s.name           = 'ServerCheck'
  s.version        = '1.0.0'
  s.summary        = 'Says why a connection to a server failed'
  s.license        = 'Apache-2.0'
  s.author         = 'Kilroy Fleet'
  s.homepage       = 'https://github.com/wielandtech-labs/kilroy-fleet'
  s.platforms      = { :ios => '16.4' }
  s.swift_version  = '5.9'
  s.source         = { git: 'https://github.com/wielandtech-labs/kilroy-fleet.git' }
  s.static_framework = true

  s.dependency 'ExpoModulesCore'

  s.source_files = '**/*.swift'
  s.pod_target_xcconfig = {
    'DEFINES_MODULE' => 'YES',
    'SWIFT_COMPILATION_MODE' => 'wholemodule'
  }
end
