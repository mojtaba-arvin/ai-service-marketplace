Pod::Spec.new do |s|
  s.name             = 'marketplace_secure_store'
  s.version          = '0.1.0'
  s.summary          = 'Encrypted Keychain storage for marketplace customer sessions and offline mutations.'
  s.description      = 'AES-GCM encrypted values with device-only Keychain-backed key material.'
  s.homepage         = 'https://github.com/mojtaba-arvin/ai-service-marketplace'
  s.license          = { :type => 'MIT' }
  s.author           = 'Marketplace Maintainers'
  s.source           = { :git => 'https://github.com/mojtaba-arvin/ai-service-marketplace.git' }
  s.source_files     = 'Classes/**/*'
  s.dependency 'Flutter'
  s.platform         = :ios, '13.0'
  s.swift_version    = '5.9'
end
