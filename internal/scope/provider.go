/*
Copyright The ORC Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

	http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package scope

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/go-logr/logr"
	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/tokens"
	osclient "github.com/gophercloud/utils/v2/client"
	"github.com/gophercloud/utils/v2/openstack/clientconfig"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/cache"
	"k8s.io/klog/v2"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"

	orcv1alpha1 "github.com/k-orc/openstack-resource-controller/v3/api/v1alpha1"
	"github.com/k-orc/openstack-resource-controller/v3/internal/logging"
	clients "github.com/k-orc/openstack-resource-controller/v3/internal/osclients"
	"github.com/k-orc/openstack-resource-controller/v3/internal/version"
)

type providerScopeFactory struct {
	clientCache   *cache.LRUExpireCache
	defaultCACert []byte
}

func (f *providerScopeFactory) NewClientScopeFromObject(ctx context.Context, ctrlClient client.Client, logger logr.Logger, objects ...orcv1alpha1.CloudCredentialsRefProvider) (Scope, error) {
	namespace, credentialsRef := func() (*string, *orcv1alpha1.CloudCredentialsReference) {
		for _, o := range objects {
			namespace, credentialsRef := o.GetCloudCredentialsRef()

			if namespace != nil && credentialsRef != nil {
				return namespace, credentialsRef
			}
		}
		return nil, nil
	}()

	if namespace == nil || credentialsRef == nil {
		return nil, fmt.Errorf("unable to get credentials from provided objects")
	}

	var cloud clientconfig.Cloud
	var caCert []byte

	var err error
	cloud, caCert, err = getCloudFromSecret(ctx, ctrlClient, *namespace, credentialsRef.SecretName, credentialsRef.CloudName)
	if err != nil {
		return nil, err
	}

	if caCert == nil {
		caCert = f.defaultCACert
	}

	if f.clientCache == nil {
		return NewProviderScope(cloud, caCert, logger)
	}

	return NewCachedProviderScope(f.clientCache, cloud, caCert, logger)
}

func getScopeCacheKey(cloud clientconfig.Cloud) (string, error) {
	key, err := computeSpewHash(cloud)
	if err != nil {
		return "", err
	}

	return fmt.Sprintf("%d", key), nil
}

type providerScope struct {
	providerClient     *gophercloud.ProviderClient
	providerClientOpts *clientconfig.ClientOpts

	// Keep track of the cache entry, so we have the possibility
	// to remove it before it expires automatically.
	providerClientCache      *cache.LRUExpireCache
	providerClientCacheKey   string
	providerClientCacheMutex sync.Mutex
	logger                   logr.Logger
}

func NewProviderScope(cloud clientconfig.Cloud, caCert []byte, logger logr.Logger) (Scope, error) {
	providerClient, clientOpts, err := NewProviderClient(cloud, caCert, logger)
	if err != nil {
		return nil, err
	}

	return &providerScope{
		providerClient:     providerClient,
		providerClientOpts: clientOpts,
		logger:             logger,
	}, nil
}

func NewCachedProviderScope(cache *cache.LRUExpireCache, cloud clientconfig.Cloud, caCert []byte, logger logr.Logger) (Scope, error) {
	key, err := getScopeCacheKey(cloud)
	if err != nil {
		return nil, fmt.Errorf("compute cloud config cache key: %w", err)
	}

	if scope, found := cache.Get(key); found {
		logger.V(6).Info("Using scope from cache")
		return scope.(Scope), nil
	}

	scope, err := NewProviderScope(cloud, caCert, logger)
	if err != nil {
		return nil, err
	}

	token, err := scope.ExtractToken()
	if err != nil {
		return nil, err
	}

	// compute the token expiration time
	expiry := time.Until(token.ExpiresAt) / 2

	ps := scope.(*providerScope)
	ps.providerClientCacheKey = key
	ps.providerClientCache = cache

	cache.Add(key, scope, expiry)

	return scope, nil
}

func (s *providerScope) checkNewClientError(err error) {
	if err == nil {
		return
	}

	var notFound *gophercloud.ErrEndpointNotFound
	if !errors.As(err, &notFound) {
		return
	}

	// Prevent concurrent modification from different reconcile steps
	s.providerClientCacheMutex.Lock()
	defer s.providerClientCacheMutex.Unlock()

	if s.providerClientCache == nil {
		return
	}

	cached, found := s.providerClientCache.Get(s.providerClientCacheKey)

	if !found || cached != s {
		return
	}

	s.logger.V(logging.Info).Info("Evicting cached provider scope: endpoint not found in catalog")
	s.providerClientCache.Remove(s.providerClientCacheKey)
	s.providerClientCache = nil
}

func (s *providerScope) NewAddressScopeClient() (clients.AddressScopeClient, error) {
	client, err := clients.NewAddressScopeClient(s.providerClient, s.providerClientOpts)
	s.checkNewClientError(err)
	return client, err
}

func (s *providerScope) NewApplicationCredentialClient() (clients.ApplicationCredentialClient, error) {
	client, err := clients.NewApplicationCredentialClient(s.providerClient, s.providerClientOpts)
	s.checkNewClientError(err)
	return client, err
}

func (s *providerScope) NewComputeClient() (clients.ComputeClient, error) {
	client, err := clients.NewComputeClient(s.providerClient, s.providerClientOpts)
	s.checkNewClientError(err)
	return client, err
}

func (s *providerScope) NewNetworkClient() (clients.NetworkClient, error) {
	client, err := clients.NewNetworkClient(s.providerClient, s.providerClientOpts)
	s.checkNewClientError(err)
	return client, err
}

func (s *providerScope) NewImageClient() (clients.ImageClient, error) {
	client, err := clients.NewImageClient(s.providerClient, s.providerClientOpts)
	s.checkNewClientError(err)
	return client, err
}

func (s *providerScope) NewIdentityClient() (clients.IdentityClient, error) {
	client, err := clients.NewIdentityClient(s.providerClient, s.providerClientOpts)
	s.checkNewClientError(err)
	return client, err
}

func (s *providerScope) NewUserClient() (clients.UserClient, error) {
	client, err := clients.NewUserClient(s.providerClient, s.providerClientOpts)
	s.checkNewClientError(err)
	return client, err
}

func (s *providerScope) NewSwiftContainerClient() (clients.SwiftContainerClient, error) {
	client, err := clients.NewSwiftContainerClient(s.providerClient, s.providerClientOpts)
	s.checkNewClientError(err)
	return client, err
}

func (s *providerScope) NewVolumeClient() (clients.VolumeClient, error) {
	client, err := clients.NewVolumeClient(s.providerClient, s.providerClientOpts)
	s.checkNewClientError(err)
	return client, err
}

func (s *providerScope) NewVolumeSnapshotClient() (clients.VolumeSnapshotClient, error) {
	client, err := clients.NewVolumeSnapshotClient(s.providerClient, s.providerClientOpts)
	s.checkNewClientError(err)
	return client, err
}

func (s *providerScope) NewVolumeTypeClient() (clients.VolumeTypeClient, error) {
	client, err := clients.NewVolumeTypeClient(s.providerClient, s.providerClientOpts)
	s.checkNewClientError(err)
	return client, err
}

func (s *providerScope) NewDomainClient() (clients.DomainClient, error) {
	client, err := clients.NewDomainClient(s.providerClient, s.providerClientOpts)
	s.checkNewClientError(err)
	return client, err
}

func (s *providerScope) NewServiceClient() (clients.ServiceClient, error) {
	client, err := clients.NewServiceClient(s.providerClient, s.providerClientOpts)
	s.checkNewClientError(err)
	return client, err
}

func (s *providerScope) NewDNSZoneClient() (clients.DNSZoneClient, error) {
	client, err := clients.NewDNSZoneClient(s.providerClient, s.providerClientOpts)
	s.checkNewClientError(err)
	return client, err
}

func (s *providerScope) NewRecordSetClient() (clients.RecordSetClient, error) {
	client, err := clients.NewRecordSetClient(s.providerClient, s.providerClientOpts)
	s.checkNewClientError(err)
	return client, err
}

func (s *providerScope) NewEndpointClient() (clients.EndpointClient, error) {
	client, err := clients.NewEndpointClient(s.providerClient, s.providerClientOpts)
	s.checkNewClientError(err)
	return client, err
}

func (s *providerScope) NewShareNetworkClient() (clients.ShareNetworkClient, error) {
	client, err := clients.NewShareNetworkClient(s.providerClient, s.providerClientOpts)
	s.checkNewClientError(err)
	return client, err
}

func (s *providerScope) NewSubnetPoolClient() (clients.SubnetPoolClient, error) {
	client, err := clients.NewSubnetPoolClient(s.providerClient, s.providerClientOpts)
	s.checkNewClientError(err)
	return client, err
}

func (s *providerScope) NewKeyPairClient() (clients.KeyPairClient, error) {
	client, err := clients.NewKeyPairClient(s.providerClient, s.providerClientOpts)
	s.checkNewClientError(err)
	return client, err
}

func (s *providerScope) NewGroupClient() (clients.GroupClient, error) {
	client, err := clients.NewGroupClient(s.providerClient, s.providerClientOpts)
	s.checkNewClientError(err)
	return client, err
}

func (s *providerScope) NewRegionClient() (clients.RegionClient, error) {
	client, err := clients.NewRegionClient(s.providerClient, s.providerClientOpts)
	s.checkNewClientError(err)
	return client, err
}

func (s *providerScope) NewRegisteredLimitClient() (clients.RegisteredLimitClient, error) {
	client, err := clients.NewRegisteredLimitClient(s.providerClient, s.providerClientOpts)
	s.checkNewClientError(err)
	return client, err
}

func (s *providerScope) NewRoleClient() (clients.RoleClient, error) {
	client, err := clients.NewRoleClient(s.providerClient, s.providerClientOpts)
	s.checkNewClientError(err)
	return client, err
}

func (s *providerScope) NewRoleAssignmentClient() (clients.RoleAssignmentClient, error) {
	client, err := clients.NewRoleAssignmentClient(s.providerClient, s.providerClientOpts)
	s.checkNewClientError(err)
	return client, err
}

func (s *providerScope) NewHostAggregateClient() (clients.HostAggregateClient, error) {
	client, err := clients.NewHostAggregateClient(s.providerClient, s.providerClientOpts)
	s.checkNewClientError(err)
	return client, err
}

func (s *providerScope) ExtractToken() (*tokens.Token, error) {
	client, err := openstack.NewIdentityV3(s.providerClient, gophercloud.EndpointOpts{})
	if err != nil {
		return nil, fmt.Errorf("create new identity service client: %w", err)
	}

	// allows to validate a token derived from application credentials
	client.MoreHeaders = map[string]string{
		"OpenStack-Identity-Access-Rules": "1.0",
	}

	return tokens.Get(context.TODO(), client, s.providerClient.Token()).ExtractToken()
}

func (s *providerScope) NewLimitClient() (clients.LimitClient, error) {
	client, err := clients.NewLimitClient(s.providerClient, s.providerClientOpts)
	s.checkNewClientError(err)
	return client, err
}

func (s *providerScope) NewLeaseClient() (clients.LeaseClient, error) {
	client, err := clients.NewLeaseClient(s.providerClient, s.providerClientOpts)
	s.checkNewClientError(err)
	return client, err
}

func NewProviderClient(cloud clientconfig.Cloud, caCert []byte, logger logr.Logger) (*gophercloud.ProviderClient, *clientconfig.ClientOpts, error) {
	clientOpts := new(clientconfig.ClientOpts)

	// We explicitly disable reading auth data from env variables by setting an invalid EnvPrefix.
	// By doing this, we make sure that the data from clouds.yaml is enough to authenticate.
	// For more information: https://github.com/gophercloud/utils/v2/blob/8677e053dcf1f05d0fa0a616094aace04690eb94/openstack/clientconfig/requests.go#L508
	clientOpts.EnvPrefix = "NO_ENV_VARIABLES_"

	if cloud.AuthInfo != nil {
		clientOpts.AuthInfo = cloud.AuthInfo
		clientOpts.AuthType = cloud.AuthType
		clientOpts.RegionName = cloud.RegionName
		clientOpts.EndpointType = cloud.EndpointType
	}

	opts, err := clientconfig.AuthOptions(clientOpts)
	if err != nil {
		return nil, nil, fmt.Errorf("auth option failed for cloud %v: %v", cloud.Cloud, err)
	}
	opts.AllowReauth = true

	provider, err := openstack.NewClient(opts.IdentityEndpoint)
	if err != nil {
		return nil, nil, fmt.Errorf("create providerClient err: %v", err)
	}

	ua := gophercloud.UserAgent{}
	ua.Prepend(fmt.Sprintf("k-orc/%s", version.Get().String()))
	provider.UserAgent = ua

	config := &tls.Config{
		MinVersion: tls.VersionTLS12,
	}
	if cloud.Verify != nil {
		config.InsecureSkipVerify = !*cloud.Verify
	}
	if caCert != nil {
		config.RootCAs = x509.NewCertPool()
		ok := config.RootCAs.AppendCertsFromPEM(caCert)
		if !ok {
			// If no certificates were successfully parsed, set RootCAs to nil to use the host's root CA
			config.RootCAs = nil
		}
	}

	provider.HTTPClient.Transport = &RoundTripper{
		RoundTripper: &http.Transport{Proxy: http.ProxyFromEnvironment, TLSClientConfig: config},
	}
	if klog.V(6).Enabled() {
		provider.HTTPClient.Transport = &osclient.RoundTripper{
			Rt:     provider.HTTPClient.Transport,
			Logger: &gophercloudLogger{logger},
		}
	}
	err = openstack.Authenticate(context.TODO(), provider, *opts)
	if err != nil {
		return nil, nil, fmt.Errorf("providerClient authentication err: %v", err)
	}

	return provider, clientOpts, nil
}

type gophercloudLogger struct {
	logger logr.Logger
}

// Printf is a default Printf method.
func (g gophercloudLogger) Printf(format string, args ...interface{}) {
	g.logger.Info(fmt.Sprintf(format, args...))
}

// getCloudFromSecret extract a Cloud from the given namespace:secretName.
func getCloudFromSecret(ctx context.Context, ctrlClient client.Client, secretNamespace string, secretName string, cloudName string) (clientconfig.Cloud, []byte, error) {
	emptyCloud := clientconfig.Cloud{}

	if secretName == "" {
		return emptyCloud, nil, nil
	}

	if cloudName == "" {
		return emptyCloud, nil, fmt.Errorf("secret name set to %v but no cloud was specified. Please set cloud_name in your machine spec", secretName)
	}

	secret := &corev1.Secret{}
	err := ctrlClient.Get(ctx, types.NamespacedName{
		Namespace: secretNamespace,
		Name:      secretName,
	}, secret)
	if err != nil {
		return emptyCloud, nil, err
	}

	content, ok := secret.Data[orcv1alpha1.CloudCredentialsConfigSecretKey]
	if !ok {
		return emptyCloud, nil, fmt.Errorf("OpenStack credentials secret %v did not contain key %v",
			secretName, orcv1alpha1.CloudCredentialsConfigSecretKey)
	}
	var clouds clientconfig.Clouds
	if err = yaml.Unmarshal(content, &clouds); err != nil {
		return emptyCloud, nil, fmt.Errorf("failed to unmarshal clouds credentials stored in secret %v: %v", secretName, err)
	}

	cloudsYaml, ok := clouds.Clouds[cloudName]
	if !ok {
		return emptyCloud, nil, fmt.Errorf("no cloud named: %v, in the provided config", cloudName)
	}

	// get caCert
	caCert, ok := secret.Data[orcv1alpha1.CloudCredencialsCASecretKey]
	if !ok {
		return cloudsYaml, nil, nil
	}

	return cloudsYaml, caCert, nil
}
