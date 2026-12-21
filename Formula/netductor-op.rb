class NetductorOp < Formula
  desc "Netductor operator (Mac client) — netductor-op only"
  homepage "https://github.com/PavelNeyman/netductor"
  version "0.9.799"
  license "MIT"
  on_macos do
    on_arm do
      url "https://github.com/PavelNeyman/netductor/releases/download/v0.9.799/netductor-op-darwin-arm64"
      sha256 "267ad88aceb28f4b03343b71fd3f870ea98443f31ce14571852f3b98482a0315"
    end
    on_intel do
      url "https://github.com/PavelNeyman/netductor/releases/download/v0.9.799/netductor-op-darwin-amd64"
      sha256 "e5a3aa3759028c12da3a1d2f2024d98c73a6d7d4a145801ee54b60b415170c0d"
    end
  end
  def install
    bin.install Dir["netductor-op-*"].first => "netductor-op"
  end
  test do
    assert_match "operator", shell_output("#{bin}/netductor-op version 2>&1")
  end
end
