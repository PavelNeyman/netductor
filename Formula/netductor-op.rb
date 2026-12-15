class NetductorOp < Formula
  desc "Netductor operator (Mac client) — netductor-op only"
  homepage "https://github.com/PavelNeyman/netductor"
  version "0.9.790"
  license "MIT"
  on_macos do
    on_arm do
      url "https://github.com/PavelNeyman/netductor/releases/download/v0.9.790/netductor-op-darwin-arm64"
      sha256 "a1e0c379d71855ea4a2868d5a687e61daee9e1f5f61edcd82b10ac082b39adb6"
    end
    on_intel do
      url "https://github.com/PavelNeyman/netductor/releases/download/v0.9.790/netductor-op-darwin-amd64"
      sha256 "fa70459f0b1e3665a76b1c6af17581aa4b8265f87c6ef6498f5d490b0a6c8007"
    end
  end
  def install
    bin.install Dir["netductor-op-*"].first => "netductor-op"
  end
  test do
    assert_match "operator", shell_output("#{bin}/netductor-op version 2>&1")
  end
end
